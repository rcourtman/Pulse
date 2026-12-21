import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import type * as TypeScript from 'typescript';

type TsModule = typeof TypeScript;

/** Read aliases from the installed package, rather than guessing icon slugs. */
export function loadLucideIconMap(frontendRoot: string): ReadonlyMap<string, string> {
  const icons = new Map<string, string>();
  let barrel: string;
  try {
    barrel = fs.readFileSync(
      path.join(frontendRoot, 'node_modules/lucide-solid/dist/esm/lucide-solid.js'),
      'utf8',
    );
  } catch {
    // A missing or changed package must fall back to its normal imports.
    return icons;
  }
  const exports = /^export\s*\{([^}]+)\}\s*from\s*['"]\.\/icons\/([a-z0-9-]+)\.js['"]\s*;?\s*$/gm;
  for (const entry of barrel.matchAll(exports)) {
    for (const alias of entry[1].matchAll(/\bdefault\s+as\s+([A-Za-z_$][\w$]*)/g)) {
      icons.set(alias[1], `lucide-solid/icons/${entry[2]}`);
    }
  }
  return icons;
}

/**
 * Vitest cannot tree-shake the icon barrel: every isolated file loads all icons.
 * Use the package's equivalent default subpath exports for named icon imports.
 * Only real top-level import declarations are rewritten, never source strings,
 * comments, re-exports, namespaces, dynamic imports or type-only declarations.
 * No test environment, file partition or isolation setting is changed.
 */
export function createLucideTestPlugin(frontendRoot: string) {
  let icons: ReadonlyMap<string, string> | undefined;
  let ts: TsModule | undefined;
  return {
    name: 'pulse-vitest-lucide-subpath',
    enforce: 'pre' as const,
    transform(code: string, id: string) {
      if (
        !code.includes('lucide-solid') ||
        /(?:^|[/\\])node_modules[/\\]/.test(id) ||
        id.includes('?') ||
        !/\.[cm]?[jt]sx?$/.test(id)
      ) {
        return null;
      }
      icons ??= loadLucideIconMap(frontendRoot);
      if (!icons.size) return null;
      ts ??= createRequire(import.meta.url)('typescript') as TsModule;
      const source = ts.createSourceFile(id, code, ts.ScriptTarget.Latest, true);
      const edits: { start: number; end: number; text: string }[] = [];
      for (const statement of source.statements) {
        if (
          !ts.isImportDeclaration(statement) ||
          !ts.isStringLiteral(statement.moduleSpecifier) ||
          statement.moduleSpecifier.text !== 'lucide-solid' ||
          statement.attributes
        ) {
          continue;
        }
        const clause = statement.importClause;
        if (
          !clause ||
          clause.isTypeOnly ||
          clause.name ||
          !clause.namedBindings ||
          !ts.isNamedImports(clause.namedBindings)
        ) {
          continue;
        }
        const rewritten: string[] = [];
        const remaining: string[] = [];
        for (const specifier of clause.namedBindings.elements) {
          const imported = specifier.propertyName ?? specifier.name;
          const subpath = !specifier.isTypeOnly && icons.get(imported.text);
          if (subpath) {
            rewritten.push(`import ${specifier.name.text} from '${subpath}';`);
          } else {
            remaining.push(specifier.getText(source));
          }
        }
        if (!rewritten.length) continue;
        if (remaining.length) {
          rewritten.push(`import { ${remaining.join(', ')} } from 'lucide-solid';`);
        }
        edits.push({
          start: statement.getStart(source),
          end: statement.end,
          text: rewritten.join('\n'),
        });
      }
      if (!edits.length) return null;
      for (const edit of edits.reverse()) {
        code = code.slice(0, edit.start) + edit.text + code.slice(edit.end);
      }
      return { code, map: null };
    },
  };
}
