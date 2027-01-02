package notifications

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
)

const (
	// maxWebhookRenderBytes caps one rendered webhook body or URL.
	maxWebhookRenderBytes = 1 << 20
	// maxWebhookTemplateText caps the text that template functions may build in
	// one custom template render.
	maxWebhookTemplateText = 32 << 20
	// maxWebhookTemplateSteps caps the template source that loop passes and
	// template calls may run, in bytes. It is far larger, because grouping
	// alerts takes a loop inside a loop.
	maxWebhookTemplateSteps = 512 << 20

	// webhookTemplateStepFunc is added after parsing, so templates cannot name it.
	webhookTemplateStepFunc = "templateStep"
	// webhookTemplateLayoutFunc is the same, for the layouts given to a time.
	webhookTemplateLayoutFunc = "templateLayout"
)

// maxWebhookTemplateTime stops loops whose passes are costly for their size,
// such as comparing long strings. It is checked on every pass.
var maxWebhookTemplateTime = 5 * time.Second

var (
	errWebhookRenderTooLarge    = errors.New("rendered output is larger than 1 MiB")
	errWebhookTemplateTooCostly = errors.New("template loops too many times or builds too much text")
)

// webhookRenderBuffer refuses output past maxWebhookRenderBytes, which stops
// the template that is writing to it.
type webhookRenderBuffer struct{ bytes.Buffer }

func (b *webhookRenderBuffer) Write(p []byte) (int, error) {
	if len(p) > maxWebhookRenderBytes-b.Len() {
		return 0, errWebhookRenderTooLarge
	}
	return b.Buffer.Write(p)
}

func executeWebhookTemplate(tmpl *template.Template, data WebhookPayloadData) ([]byte, error) {
	var buf webhookRenderBuffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// webhookTemplateBudget stops a custom template that works without printing.
// The output cap cannot see such a template, and text/template has no way to
// cancel a render. A template takes one budget, so it is good for one render.
type webhookTemplateBudget struct {
	text      int64
	steps     int64
	timeLimit time.Duration
	deadline  time.Time
}

func (b *webhookTemplateBudget) spendText(n int64) error { return b.spend(&b.text, n) }
func (b *webhookTemplateBudget) spendStep(n int64) error { return b.spend(&b.steps, n) }

func (b *webhookTemplateBudget) spend(left *int64, n int64) error {
	if b.deadline.IsZero() {
		b.deadline = time.Now().Add(b.timeLimit)
	}
	if n > *left || time.Now().After(b.deadline) {
		b.text, b.steps = 0, 0
		return errWebhookTemplateTooCostly
	}
	*left -= n
	return nil
}

// parseCustomWebhookTemplate parses a template somebody submitted. Every loop
// pass and template call, the only ways to repeat work, spends the budget.
func parseCustomWebhookTemplate(name, source string) (*template.Template, error) {
	return parseCustomWebhookTemplateWithin(name, source, maxWebhookTemplateTime)
}

func parseCustomWebhookTemplateWithin(name, source string, timeLimit time.Duration) (*template.Template, error) {
	budget := &webhookTemplateBudget{text: maxWebhookTemplateText, steps: maxWebhookTemplateSteps, timeLimit: timeLimit}
	tmpl, err := template.New(name).Funcs(budget.limitFuncs(templateFuncMap())).Parse(source)
	if err != nil {
		return nil, err
	}
	tmpl.Funcs(template.FuncMap{
		webhookTemplateStepFunc: func(n int) (string, error) { return "", budget.spendStep(int64(n)) },
		// A formatted time can be several times longer than its layout.
		webhookTemplateLayoutFunc: func(layout string) (string, error) { return layout, budget.spendText(10 * int64(len(layout))) },
	})
	if name := recursiveWebhookTemplate(tmpl); name != "" {
		return nil, fmt.Errorf("template %q calls itself", name)
	}
	for _, defined := range tmpl.Templates() {
		if defined.Tree != nil && defined.Root != nil {
			size := meterWebhookTemplateLoops(defined.Root)
			if err := refuseWebhookByteMethods(defined.Root); err != nil {
				return nil, err
			}
			meterWebhookTimeLayouts(defined.Root)
			chargeWebhookTemplateList(defined.Root, size)
		}
	}
	return tmpl, nil
}

// recursiveWebhookTemplate returns the name of a template that can call itself,
// or "". Each nested call takes stack, which the budget does not count, and
// running out of stack stops Pulse.
func recursiveWebhookTemplate(tmpl *template.Template) string {
	calls := make(map[string][]string)
	for _, defined := range tmpl.Templates() {
		if defined.Tree != nil {
			calls[defined.Name()] = webhookTemplateCalls(defined.Root, nil)
		}
	}
	finished := make(map[string]bool) // Present but false while being visited.
	var visit func(name string) string
	visit = func(name string) string {
		if done, seen := finished[name]; seen {
			if done {
				return ""
			}
			return name
		}
		finished[name] = false
		for _, called := range calls[name] {
			if found := visit(called); found != "" {
				return found
			}
		}
		finished[name] = true
		return ""
	}
	for name := range calls {
		if found := visit(name); found != "" {
			return found
		}
	}
	return ""
}

// webhookTemplateCalls appends the names of the templates called under list.
func webhookTemplateCalls(list *parse.ListNode, names []string) []string {
	if list == nil {
		return names
	}
	for _, node := range list.Nodes {
		var branch *parse.BranchNode
		switch n := node.(type) {
		case *parse.TemplateNode:
			names = append(names, n.Name)
			continue
		case *parse.IfNode:
			branch = &n.BranchNode
		case *parse.WithNode:
			branch = &n.BranchNode
		case *parse.RangeNode:
			branch = &n.BranchNode
		default:
			continue
		}
		names = webhookTemplateCalls(branch.List, names)
		names = webhookTemplateCalls(branch.ElseList, names)
	}
	return names
}

// chargeWebhookTemplateList makes list spend size each time it runs.
func chargeWebhookTemplateList(list *parse.ListNode, size int) {
	charge := template.Must(template.New("").
		Funcs(template.FuncMap{webhookTemplateStepFunc: func(int) string { return "" }}).
		Parse(fmt.Sprintf("{{%s %d}}", webhookTemplateStepFunc, size)))
	list.Nodes = append(charge.Root.Nodes[:1:1], list.Nodes...)
}

// meterWebhookTemplateLoops makes every loop body under list spend its size on
// each pass, and returns the size of list, loop bodies counted once.
func meterWebhookTemplateLoops(list *parse.ListNode) int {
	const nodeSize, passSize = 16, 80 // Even an empty loop pass costs something.
	size := nodeSize
	if list == nil {
		return size
	}
	for _, node := range list.Nodes {
		var branch *parse.BranchNode
		switch n := node.(type) {
		case *parse.IfNode:
			branch = &n.BranchNode
		case *parse.WithNode:
			branch = &n.BranchNode
		case *parse.RangeNode:
			branch = &n.BranchNode
		default:
			size += nodeSize + len(node.String())
			continue
		}
		bodySize := meterWebhookTemplateLoops(branch.List)
		if branch.NodeType == parse.NodeRange {
			chargeWebhookTemplateList(branch.List, bodySize+passSize)
		}
		size += nodeSize + len(branch.Pipe.String()) + bodySize + meterWebhookTemplateLoops(branch.ElseList)
	}
	return size
}

// webhookByteMethod matches the methods of a time that return bytes. They have
// no use in a template, and appending to bytes escapes the budget.
var webhookByteMethod = regexp.MustCompile(`^(Append(Format|Text|Binary)|Marshal(JSON|Text|Binary)|Gob(En|De)code)$`)

func refuseWebhookByteMethods(root *parse.ListNode) error {
	var refused error
	walkWebhookTemplateFields(root, func(names []string) {
		for _, name := range names {
			if webhookByteMethod.MatchString(name) {
				refused = fmt.Errorf("template cannot use .%s", name)
			}
		}
	})
	return refused
}

// meterWebhookTimeLayouts makes the layout given to a time's Format method spend
// its size. A layout of "1"s doubles each time it is formatted in November.
func meterWebhookTimeLayouts(node parse.Node) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				meterWebhookTimeLayouts(child)
			}
		}
	case *parse.IfNode:
		meterWebhookBranchLayouts(&n.BranchNode)
	case *parse.WithNode:
		meterWebhookBranchLayouts(&n.BranchNode)
	case *parse.RangeNode:
		meterWebhookBranchLayouts(&n.BranchNode)
	case *parse.ActionNode:
		meterWebhookTimeLayouts(n.Pipe)
	case *parse.TemplateNode:
		meterWebhookTimeLayouts(n.Pipe)
	case *parse.ChainNode:
		meterWebhookTimeLayouts(n.Node)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		var cmds []*parse.CommandNode
		for i, cmd := range n.Cmds {
			for _, arg := range cmd.Args {
				meterWebhookTimeLayouts(arg)
			}
			if formatsWebhookTime(cmd) {
				for j := 1; j < len(cmd.Args); j++ {
					pipe := webhookLayoutPipe()
					pipe.Cmds[0].Args[1] = cmd.Args[j]
					cmd.Args[j] = pipe
				}
				if i > 0 { // The layout is piped in.
					metered := webhookLayoutPipe().Cmds[0]
					metered.Args = metered.Args[:1]
					cmds = append(cmds, metered)
				}
			}
			cmds = append(cmds, cmd)
		}
		n.Cmds = cmds
	}
}

// walkWebhookTemplateFields visits every field and method chain under node.
func walkWebhookTemplateFields(node parse.Node, visit func(names []string)) {
	branch := func(b *parse.BranchNode) {
		walkWebhookTemplateFields(b.Pipe, visit)
		walkWebhookTemplateFields(b.List, visit)
		walkWebhookTemplateFields(b.ElseList, visit)
	}
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				walkWebhookTemplateFields(child, visit)
			}
		}
	case *parse.IfNode:
		branch(&n.BranchNode)
	case *parse.WithNode:
		branch(&n.BranchNode)
	case *parse.RangeNode:
		branch(&n.BranchNode)
	case *parse.ActionNode:
		walkWebhookTemplateFields(n.Pipe, visit)
	case *parse.TemplateNode:
		walkWebhookTemplateFields(n.Pipe, visit)
	case *parse.PipeNode:
		if n != nil {
			for _, cmd := range n.Cmds {
				for _, arg := range cmd.Args {
					walkWebhookTemplateFields(arg, visit)
				}
			}
		}
	case *parse.ChainNode:
		visit(n.Field)
		walkWebhookTemplateFields(n.Node, visit)
	case *parse.FieldNode:
		visit(n.Ident)
	case *parse.VariableNode:
		visit(n.Ident[1:])
	}
}

func meterWebhookBranchLayouts(branch *parse.BranchNode) {
	meterWebhookTimeLayouts(branch.Pipe)
	meterWebhookTimeLayouts(branch.List)
	meterWebhookTimeLayouts(branch.ElseList)
}

func formatsWebhookTime(cmd *parse.CommandNode) bool {
	var names []string
	switch n := cmd.Args[0].(type) {
	case *parse.FieldNode:
		names = n.Ident
	case *parse.VariableNode:
		names = n.Ident[1:]
	case *parse.ChainNode:
		names = n.Field
	}
	return len(names) > 0 && names[len(names)-1] == "Format"
}

// webhookLayoutPipe returns a pipeline that meters its one argument.
func webhookLayoutPipe() *parse.PipeNode {
	metered := template.Must(template.New("").
		Funcs(template.FuncMap{webhookTemplateLayoutFunc: func(layout string) string { return layout }}).
		Parse(fmt.Sprintf("{{%s \"\"}}", webhookTemplateLayoutFunc)))
	return metered.Root.Nodes[0].(*parse.ActionNode).Pipe
}

// limitFuncs makes the functions that build text spend what they are given and
// what they return. Otherwise a variable could double itself on every pass.
func (b *webhookTemplateBudget) limitFuncs(funcs template.FuncMap) template.FuncMap {
	// text/template's own versions of these are not limited.
	funcs["print"] = fmt.Sprint
	funcs["println"] = fmt.Sprintln
	funcs["html"] = template.HTMLEscaper
	funcs["js"] = template.JSEscaper

	limited := make(template.FuncMap, len(funcs))
	for name, fn := range funcs {
		switch f := fn.(type) {
		case func(string) string:
			limited[name] = func(s string) (string, error) {
				return b.build(int64(len(s)), func() string { return f(s) })
			}
		case func(any) string:
			limited[name] = func(v any) (string, error) {
				return b.build(textSize(v), func() string { return f(v) })
			}
		case func(...any) string:
			limited[name] = func(args ...any) (string, error) {
				size := int64(0)
				for _, arg := range args {
					size += textSize(arg)
				}
				return b.build(size, func() string { return f(args...) })
			}
		case func(string, ...any) string:
			limited[name] = func(format string, args ...any) (string, error) {
				return b.build(maxFormattedSize(format, args), func() string { return f(format, args...) })
			}
		default:
			// Also covered by TestWebhookTemplateFunctionsAreLimited.
			panic(fmt.Sprintf("webhook template function %q has no limit", name))
		}
	}
	return limited
}

func (b *webhookTemplateBudget) build(size int64, text func() string) (string, error) {
	if err := b.spendText(size); err != nil {
		return "", err
	}
	built := text()
	if len(built) > maxWebhookRenderBytes {
		return "", errWebhookTemplateTooCostly
	}
	return built, b.spendText(int64(len(built)))
}

func textSize(v any) int64 {
	switch s := v.(type) {
	case string:
		return int64(len(s))
	case []byte:
		return int64(len(s))
	}
	return int64(len(fmt.Sprint(v)))
}

var (
	// formatDirective matches one printf directive with its verb.
	formatDirective = regexp.MustCompile(`%[-+# 0-9.*\[\]]*[^-+# 0-9.*\[\]]?`)
	formatNumber    = regexp.MustCompile(`[0-9]+`)
)

// maxFormattedSize estimates, from above, how much text printf builds before
// escaping. A short format can repeat a long argument or ask for wide padding.
func maxFormattedSize(format string, args []any) int64 {
	widest := int64(0)
	widen := func(n int64) { widest = max(widest, min(max(n, -n), maxWebhookTemplateText)) }
	directives := strings.Join(formatDirective.FindAllString(format, -1), " ")
	for _, number := range formatNumber.FindAllString(directives, -1) {
		n, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			n = maxWebhookTemplateText
		}
		widen(n)
	}
	longest, values := int64(0), int64(1)
	for _, arg := range args {
		value := reflect.ValueOf(arg)
		// "*" takes a width from an argument of any integer type.
		if strings.Contains(directives, "*") {
			switch {
			case value.CanInt():
				widen(max(value.Int(), -maxWebhookTemplateText))
			case value.CanUint():
				widen(int64(min(value.Uint(), maxWebhookTemplateText)))
			}
		}
		size := textSize(arg)
		switch value.Kind() {
		case reflect.String:
			if strings.ContainsAny(directives, "qxX#") {
				size *= 6 // Each byte can become an escape such as "0xff ".
			}
		case reflect.Slice, reflect.Array, reflect.Map, reflect.Struct, reflect.Pointer:
			// Width applies to every value inside, and "%#v" names every field.
			values = max(values, size)
			size *= 64
			if strings.ContainsAny(directives, "fF") {
				size *= 6
			}
		default:
			size += 700 // "%f" writes a large number out in full.
		}
		longest = max(longest, size)
	}
	perDirective := longest + 64 + widest*values // 64 covers notes such as "%!d(string=".
	return int64(len(format)) + int64(strings.Count(format, "%"))*perDirective
}

// webhookTextReady matches actions that already build JSON text.
var webhookTextReady = regexp.MustCompile(`\b(jsonString|js|` + webhookTemplateStepFunc + `)\b|%q`)

// escapeWebhookTemplateText passes every value the template prints through
// jsonString, unless the template does that itself.
func escapeWebhookTemplateText(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.ActionNode:
			if len(n.Pipe.Decl) == 0 && !webhookTextReady.MatchString(n.Pipe.String()) {
				n.Pipe.Cmds = append(n.Pipe.Cmds, jsonStringCommand())
			}
		case *parse.IfNode:
			escapeWebhookTemplateText(n.List)
			escapeWebhookTemplateText(n.ElseList)
		case *parse.WithNode:
			escapeWebhookTemplateText(n.List)
			escapeWebhookTemplateText(n.ElseList)
		case *parse.RangeNode:
			escapeWebhookTemplateText(n.List)
			escapeWebhookTemplateText(n.ElseList)
		}
	}
}

func jsonStringCommand() *parse.CommandNode {
	piped := template.Must(template.New("").Funcs(templateFuncMap()).Parse(`{{"" | jsonString}}`))
	return piped.Root.Nodes[0].(*parse.ActionNode).Pipe.Cmds[1]
}
