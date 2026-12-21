import fs from 'node:fs';
import path from 'node:path';
import ts from 'typescript';

const sourceRoot = path.resolve('src');
const sourceFiles = [];

const collectSourceFiles = (directory) => {
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    const entryPath = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      if (entry.name !== '__tests__') collectSourceFiles(entryPath);
    } else if (entry.isFile() && entry.name.endsWith('.tsx') && !entry.name.includes('.test.')) {
      sourceFiles.push(entryPath);
    }
  }
};

collectSourceFiles(sourceRoot);

const diagnostics = [];
const TABLE_ROW_TAGS = new Set(['tr', 'TableRow']);
const INTERACTIVE_ROW_ROLES = new Set(['button', 'link']);

const getStaticString = (initializer) => {
  let value = ts.isJsxExpression(initializer) ? initializer.expression : initializer;
  while (value && ts.isParenthesizedExpression(value)) value = value.expression;
  return value && (ts.isStringLiteral(value) || ts.isNoSubstitutionTemplateLiteral(value))
    ? value.text
    : undefined;
};

const getStaticTabIndexNumber = (attribute) => {
  if (!attribute.initializer) return undefined;
  const staticString = getStaticString(attribute.initializer);
  if (staticString !== undefined) {
    const trimmed = staticString.trim();
    if (/^[+-]?\d+$/.test(trimmed)) return Number.parseInt(trimmed, 10);
    return undefined;
  }
  if (!ts.isJsxExpression(attribute.initializer) || !attribute.initializer.expression) {
    return undefined;
  }
  let expr = attribute.initializer.expression;
  while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
  if (ts.isNumericLiteral(expr)) return Number.parseInt(expr.text, 10);
  if (ts.isPrefixUnaryExpression(expr) && ts.isNumericLiteral(expr.operand)) {
    const num = Number.parseInt(expr.operand.text, 10);
    if (expr.operator === ts.SyntaxKind.MinusToken) return -num;
    if (expr.operator === ts.SyntaxKind.PlusToken) return num;
  }
  return undefined;
};

for (const sourcePath of sourceFiles.sort()) {
  const relativePath = path.relative(process.cwd(), sourcePath).replaceAll(path.sep, '/');
  const sourceText = fs.readFileSync(sourcePath, 'utf8');
  const sourceFile = ts.createSourceFile(
    sourcePath,
    sourceText,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX,
  );

  const visit = (node) => {
    const element =
      ts.isJsxElement(node) || ts.isJsxSelfClosingElement(node)
        ? ts.isJsxElement(node)
          ? node.openingElement
          : node
        : undefined;
    if (element) {
      const tagName = element.tagName.getText(sourceFile);
      const isTableRow = TABLE_ROW_TAGS.has(tagName);
      const tabIndex = element.attributes.properties.find(
        (attribute) =>
          ts.isJsxAttribute(attribute) &&
          ['tabIndex', 'tabindex'].includes(attribute.name.getText(sourceFile)),
      );
      if (tabIndex && ts.isJsxAttribute(tabIndex)) {
        const numericTabIndex = getStaticTabIndexNumber(tabIndex);
        if (numericTabIndex !== undefined) {
          if (isTableRow && numericTabIndex >= 0) {
            const position = sourceFile.getLineAndCharacterOfPosition(
              tabIndex.getStart(sourceFile),
            );
            diagnostics.push(
              `${relativePath}:${position.line + 1}:${position.character + 1} ` +
                'native data-table rows must not enter the tab sequence; put disclosure behaviour on a button inside the row',
            );
          } else if (!isTableRow && numericTabIndex > 0) {
            const position = sourceFile.getLineAndCharacterOfPosition(
              tabIndex.getStart(sourceFile),
            );
            diagnostics.push(
              `${relativePath}:${position.line + 1}:${position.character + 1} ` +
                `positive tabIndex (${numericTabIndex}) breaks natural keyboard focus order (WCAG 2.4.3); use 0, -1, or DOM order`,
            );
          }
        }
      }

      if (isTableRow) {
        const role = element.attributes.properties.find(
          (attribute) =>
            ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === 'role',
        );
        const roleValue =
          role && ts.isJsxAttribute(role) && role.initializer
            ? getStaticString(role.initializer)?.trim().toLowerCase()
            : undefined;
        if (roleValue && INTERACTIVE_ROW_ROLES.has(roleValue)) {
          const position = sourceFile.getLineAndCharacterOfPosition(role.getStart(sourceFile));
          diagnostics.push(
            `${relativePath}:${position.line + 1}:${position.character + 1} ` +
              `table rows must not override row semantics with role="${roleValue}"; put interactive controls inside a cell`,
          );
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(sourceFile);
}

if (diagnostics.length > 0) {
  console.error('Table row accessibility audit failed:\n');
  diagnostics.forEach((diagnostic) => console.error(`- ${diagnostic}`));
  process.exit(1);
}

console.log(`Table row accessibility audit passed (${sourceFiles.length} TSX files checked).`);
