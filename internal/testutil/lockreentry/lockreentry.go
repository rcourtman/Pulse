// Package lockreentry statically finds code paths that acquire a struct's
// mutex while the same goroutine already holds it.
//
// Go mutexes are not reentrant. A second Lock on a held sync.Mutex blocks
// forever. A nested RLock on a sync.RWMutex works until a writer queues
// between the two read locks, and then the reader and the writer wait for each
// other. Pulse #5089 was the second kind: a poll writer queued behind a
// connection-status reader that called back into a helper taking the same
// Monitor.mu read lock, and polling stopped for ten hours while /api/health
// still answered.
//
// The analysis is deliberately conservative so that a reported violation is
// worth reading:
//
//   - A lock is held from a non-deferred Lock/RLock until the next
//     non-deferred Unlock/RUnlock on the same variable in source order. A
//     deferred unlock keeps it held for the rest of the function. Distinct
//     receivers and parameters of the guarded type are distinct mutexes.
//   - Lock changes inside a block that ends in return, break, continue, goto
//     or panic stay inside that block; the code after it does not see them.
//   - Function literals and go statements are skipped, because they usually
//     run after the lock is released.
//   - A call is followed only when it is a method on the guarded type made
//     through the same receiver or parameter, or a package function that is
//     passed that receiver or parameter.
//   - A function acquires the lock when it locks it itself, or calls
//     something that does while not holding it. A function whose first lock
//     event is an unlock is treated as running under its caller's lock and is
//     never counted as acquiring.
//
// It can miss paths (branch-sensitive unlocks, closures run synchronously,
// interface calls, other packages), so an empty result is not a proof of
// absence. It does not report anything the source order does not show.
package lockreentry

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Guard names the mutex field to check.
type Guard struct {
	// Type is the struct type name declared in the package, for example
	// "Monitor".
	Type string
	// Field is the mutex field on that type, for example "mu".
	Field string
}

// Violation is one call or lock made while the guarded mutex is held.
type Violation struct {
	// Position is the file:line:column of the nested call or lock.
	Position string
	// Function is the function holding the lock.
	Function string
	// Held is "Lock" or "RLock", the mode held at Position, or "the caller's
	// lock" when the function runs under a lock its caller took.
	Held string
	// Path lists the call chain from the nested call down to the function
	// that acquires the lock again. A direct second lock has an empty path.
	Path []string
}

func (v Violation) String() string {
	if len(v.Path) == 0 {
		return fmt.Sprintf("%s: %s locks again while holding %s", v.Position, v.Function, v.Held)
	}
	return fmt.Sprintf("%s: %s holds %s and calls %s, which acquires it again",
		v.Position, v.Function, v.Held, strings.Join(v.Path, " -> "))
}

// Result summarises one analysis.
type Result struct {
	// Functions is the number of methods and package functions that can
	// reach the guarded mutex through a receiver or parameter.
	Functions int
	// Acquiring is how many of them acquire the mutex, directly or through
	// calls.
	Acquiring int
	// LockSites is the number of non-deferred Lock/RLock calls found.
	LockSites  int
	Violations []Violation
}

type eventKind int

const (
	eventLock eventKind = iota
	eventRLock
	eventUnlock
	eventRUnlock
	eventCall
	// eventScopeOpen and eventScopeClose bracket a block that always leaves
	// the enclosing flow (return, break, continue, goto or panic). Lock
	// changes inside it do not reach the statements after it.
	eventScopeOpen
	eventScopeClose
)

type event struct {
	pos      token.Pos
	kind     eventKind
	deferred bool
	callee   string
	// vars are the guarded-type variables the event applies to: the owner
	// of the mutex for lock events, the receiver or arguments for calls.
	vars []string
}

type function struct {
	name   string
	events []event
}

// walk visits the non-deferred events in source order with held tracked per
// variable. Every guarded variable a function can see is a
// receiver or parameter, so a function whose first event on a variable is an
// unlock expects its caller to hold that variable's lock.
func (fn *function) walk(visit func(ev event, held map[string]string)) {
	held := map[string]string{}
	seen := map[string]bool{}
	for _, ev := range fn.events {
		if ev.deferred || len(ev.vars) != 1 || ev.kind == eventCall || seen[ev.vars[0]] {
			continue
		}
		seen[ev.vars[0]] = true
		if ev.kind == eventUnlock || ev.kind == eventRUnlock {
			held[ev.vars[0]] = "the caller's lock"
		}
	}
	var saved []map[string]string
	for _, ev := range fn.events {
		if ev.deferred {
			continue
		}
		switch ev.kind {
		case eventScopeOpen:
			saved = append(saved, maps.Clone(held))
			continue
		case eventScopeClose:
			held = saved[len(saved)-1]
			saved = saved[:len(saved)-1]
			continue
		}
		visit(ev, held)
		switch ev.kind {
		case eventLock:
			held[ev.vars[0]] = "Lock"
		case eventRLock:
			held[ev.vars[0]] = "RLock"
		case eventUnlock, eventRUnlock:
			delete(held, ev.vars[0])
		}
	}
}

// entersHeld reports whether the function expects its caller to hold the
// lock: its first lock event is an unlock.
func (fn *function) entersHeld() bool {
	for _, ev := range fn.events {
		if ev.deferred {
			continue
		}
		switch ev.kind {
		case eventUnlock, eventRUnlock:
			return true
		case eventLock, eventRLock:
			return false
		}
	}
	return false
}

func heldAny(held map[string]string, vars []string) string {
	for _, v := range vars {
		if mode := held[v]; mode != "" {
			return mode
		}
	}
	return ""
}

// Package is the parsed non-test source of one Go package directory.
type Package struct {
	dir   string
	fset  *token.FileSet
	files []*ast.File
}

// Load parses the non-test Go files in dir.
func Load(dir string) (*Package, error) {
	fset := token.NewFileSet()
	files, err := parsePackage(fset, dir)
	if err != nil {
		return nil, err
	}
	return &Package{dir: dir, fset: fset, files: files}, nil
}

// Analyze loads dir and reports nested acquisitions of one guard.
func Analyze(dir string, guard Guard) (Result, error) {
	pkg, err := Load(dir)
	if err != nil {
		return Result{}, err
	}
	return pkg.Analyze(guard)
}

// Guards lists every named sync.Mutex or sync.RWMutex field, by value or
// pointer, on the struct types the package declares, sorted by type and
// field.
func (p *Package) Guards() []Guard {
	var guards []Guard
	for _, file := range p.files {
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, field := range st.Fields.List {
					if !isSyncMutex(field.Type) {
						continue
					}
					for _, n := range field.Names {
						if n.Name != "_" {
							guards = append(guards, Guard{Type: ts.Name.Name, Field: n.Name})
						}
					}
				}
			}
		}
	}
	sort.Slice(guards, func(i, j int) bool {
		if guards[i].Type != guards[j].Type {
			return guards[i].Type < guards[j].Type
		}
		return guards[i].Field < guards[j].Field
	})
	return guards
}

func isSyncMutex(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "sync" && (sel.Sel.Name == "Mutex" || sel.Sel.Name == "RWMutex")
}

// Analyze reports nested acquisitions of guard.Type.guard.Field.
func (p *Package) Analyze(guard Guard) (Result, error) {
	if guard.Type == "" || guard.Field == "" {
		return Result{}, fmt.Errorf("lockreentry: guard type and field are required")
	}
	dir, fset, files := p.dir, p.fset, p.files
	if !declaresField(files, guard) {
		return Result{}, fmt.Errorf("lockreentry: %s.%s is not declared in %s", guard.Type, guard.Field, dir)
	}

	methods := map[string]bool{}
	helpers := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if receiverIs(fd, guard.Type) {
				methods[fd.Name.Name] = true
			} else if fd.Recv == nil && len(paramsOfType(fd, guard.Type)) > 0 {
				helpers[fd.Name.Name] = true
			}
		}
	}

	funcs := map[string]*function{}
	var order []string
	for _, file := range files {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			vars := map[string]bool{}
			var name string
			switch {
			case receiverIs(fd, guard.Type):
				name = guard.Type + "." + fd.Name.Name
				for _, n := range fd.Recv.List[0].Names {
					vars[n.Name] = true
				}
			case fd.Recv == nil && helpers[fd.Name.Name]:
				name = fd.Name.Name
			default:
				continue
			}
			for _, n := range paramsOfType(fd, guard.Type) {
				vars[n] = true
			}
			delete(vars, "_")
			fn := &function{name: name}
			collectEvents(fd.Body, false, vars, guard, methods, helpers, fn)
			sort.SliceStable(fn.events, func(i, j int) bool { return fn.events[i].pos < fn.events[j].pos })
			funcs[name] = fn
			order = append(order, name)
		}
	}
	sort.Strings(order)

	// acquires[f] is the chain by which f acquires the lock from an unlocked
	// state. A function whose first lock event is an unlock runs under its
	// caller's lock and hands it back before returning, so from the caller's
	// side it never acquires anything; its own body is still checked below.
	acquires := map[string][]string{}
	lockSites := 0
	for _, name := range order {
		fn := funcs[name]
		for _, ev := range fn.events {
			if !ev.deferred && (ev.kind == eventLock || ev.kind == eventRLock) {
				lockSites++
				if !fn.entersHeld() {
					acquires[name] = []string{name}
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, name := range order {
			fn := funcs[name]
			if acquires[name] != nil || fn.entersHeld() {
				continue
			}
			fn.walk(func(ev event, held map[string]string) {
				if acquires[name] == nil && ev.kind == eventCall && acquires[ev.callee] != nil && heldAny(held, ev.vars) == "" {
					acquires[name] = append([]string{name}, acquires[ev.callee]...)
					changed = true
				}
			})
		}
	}

	result := Result{Functions: len(funcs), Acquiring: len(acquires), LockSites: lockSites}
	for _, name := range order {
		funcs[name].walk(func(ev event, held map[string]string) {
			mode := heldAny(held, ev.vars)
			if mode == "" {
				return
			}
			switch ev.kind {
			case eventLock, eventRLock:
				result.Violations = append(result.Violations, Violation{
					Position: relativePosition(fset, dir, ev.pos),
					Function: name,
					Held:     mode,
				})
			case eventCall:
				if acquires[ev.callee] != nil {
					result.Violations = append(result.Violations, Violation{
						Position: relativePosition(fset, dir, ev.pos),
						Function: name,
						Held:     mode,
						Path:     append([]string(nil), acquires[ev.callee]...),
					})
				}
			}
		})
	}
	return result, nil
}

func collectEvents(root ast.Node, deferred bool, vars map[string]bool, guard Guard, methods, helpers map[string]bool, fn *function) {
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit, *ast.GoStmt:
			return false
		case *ast.BlockStmt:
			if leavesFlow(x.List) {
				collectScoped(x.Lbrace, x.Rbrace, x.List, deferred, vars, guard, methods, helpers, fn)
				return false
			}
		case *ast.CaseClause:
			if leavesFlow(x.Body) {
				collectScoped(x.Colon, x.End(), x.Body, deferred, vars, guard, methods, helpers, fn)
				return false
			}
		case *ast.CommClause:
			if leavesFlow(x.Body) {
				collectScoped(x.Colon, x.End(), x.Body, deferred, vars, guard, methods, helpers, fn)
				return false
			}
		case *ast.DeferStmt:
			collectEvents(x.Call, true, vars, guard, methods, helpers, fn)
			return false
		case *ast.CallExpr:
			if kind, owner, ok := lockCall(x, vars, guard.Field); ok {
				fn.events = append(fn.events, event{pos: x.Pos(), kind: kind, deferred: deferred, vars: []string{owner}})
				return true
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && vars[id.Name] && methods[sel.Sel.Name] {
					fn.events = append(fn.events, event{pos: x.Pos(), kind: eventCall, deferred: deferred, callee: guard.Type + "." + sel.Sel.Name, vars: []string{id.Name}})
				}
			}
			if name := calledName(x.Fun); name != "" && helpers[name] {
				if passed := passedVars(x.Args, vars); len(passed) > 0 {
					fn.events = append(fn.events, event{pos: x.Pos(), kind: eventCall, deferred: deferred, callee: name, vars: passed})
				}
			}
		}
		return true
	})
}

func collectScoped(open, close token.Pos, body []ast.Stmt, deferred bool, vars map[string]bool, guard Guard, methods, helpers map[string]bool, fn *function) {
	fn.events = append(fn.events, event{pos: open, kind: eventScopeOpen})
	for _, stmt := range body {
		collectEvents(stmt, deferred, vars, guard, methods, helpers, fn)
	}
	fn.events = append(fn.events, event{pos: close, kind: eventScopeClose})
}

// leavesFlow reports whether a statement list always transfers control away
// from the statements that follow its block.
func leavesFlow(body []ast.Stmt) bool {
	if len(body) == 0 {
		return false
	}
	switch last := body[len(body)-1].(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.ExprStmt:
		call, ok := last.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "panic"
	}
	return false
}

func lockCall(call *ast.CallExpr, vars map[string]bool, field string) (eventKind, string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, "", false
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	if !ok || inner.Sel.Name != field {
		return 0, "", false
	}
	id, ok := inner.X.(*ast.Ident)
	if !ok || !vars[id.Name] {
		return 0, "", false
	}
	switch sel.Sel.Name {
	case "Lock":
		return eventLock, id.Name, true
	case "RLock":
		return eventRLock, id.Name, true
	case "Unlock":
		return eventUnlock, id.Name, true
	case "RUnlock":
		return eventRUnlock, id.Name, true
	}
	return 0, "", false
}

func calledName(fun ast.Expr) string {
	switch x := fun.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.IndexExpr:
		return calledName(x.X)
	case *ast.IndexListExpr:
		return calledName(x.X)
	}
	return ""
}

func passedVars(args []ast.Expr, vars map[string]bool) []string {
	var passed []string
	for _, arg := range args {
		if id, ok := arg.(*ast.Ident); ok && vars[id.Name] {
			passed = append(passed, id.Name)
		}
	}
	return passed
}

func typeIs(expr ast.Expr, name string) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name == name
	case *ast.IndexExpr:
		return typeIs(x.X, name)
	case *ast.IndexListExpr:
		return typeIs(x.X, name)
	}
	return false
}

func receiverIs(fd *ast.FuncDecl, name string) bool {
	return fd.Recv != nil && len(fd.Recv.List) == 1 && typeIs(fd.Recv.List[0].Type, name)
}

func paramsOfType(fd *ast.FuncDecl, name string) []string {
	var names []string
	for _, field := range fd.Type.Params.List {
		if !typeIs(field.Type, name) {
			continue
		}
		for _, n := range field.Names {
			names = append(names, n.Name)
		}
	}
	return names
}

func declaresField(files []*ast.File, guard Guard) bool {
	for _, file := range files {
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || ts.Name.Name != guard.Type {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, field := range st.Fields.List {
					for _, n := range field.Names {
						if n.Name == guard.Field {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func parsePackage(fset *token.FileSet, dir string) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("lockreentry: read %s: %w", dir, err)
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("lockreentry: parse %s: %w", name, err)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("lockreentry: no Go files in %s", dir)
	}
	return files, nil
}

func relativePosition(fset *token.FileSet, dir string, pos token.Pos) string {
	p := fset.Position(pos)
	if rel, err := filepath.Rel(dir, p.Filename); err == nil {
		p.Filename = rel
	}
	return p.String()
}
