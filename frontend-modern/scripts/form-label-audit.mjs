import fs from 'node:fs';
import path from 'node:path';
import ts from 'typescript';

const sourceRoot = path.resolve('src');

const sourceFiles = [];
const collectSourceFiles = (directory) => {
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    const entryPath = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      collectSourceFiles(entryPath);
    } else if (entry.isFile() && entry.name.endsWith('.tsx')) {
      sourceFiles.push(entryPath);
    }
  }
};

collectSourceFiles(sourceRoot);

const labelableElements = new Set([
  'button',
  'input',
  'meter',
  'output',
  'progress',
  'select',
  'textarea',
]);
const formControlElements = new Set(['input', 'select', 'textarea']);
const nonTextInputTypes = new Set(['hidden', 'submit', 'button', 'reset']);
// Pre-existing production files containing native form controls that rely only
// on placeholder text (missing <label>, aria-label, aria-labelledby, or title).
// Ratcheted by per-file maximum so zero new unlabelled controls can land while
// remaining merge-safe as open PRs or follow-up UI fixes burn the count down.
const PREEXISTING_UNLABELLED_CONTROL_LIMITS = new Map([
  ['src/components/Alerts/AlertResourceTableDesktop.tsx', 1],
  ['src/components/Settings/InfrastructureAgentDoctorPage.tsx', 1],
  ['src/components/Settings/InfrastructureInstallerSection.tsx', 2],
  ['src/components/SetupWizard/steps/WelcomeStep.tsx', 1],
  ['src/components/shared/WebInterfaceUrlField.tsx', 1],
]);
const diagnostics = [];

const isTestOrStoryFile = (relativePath) =>
  relativePath.includes('/__tests__/') ||
  relativePath.includes('.test.') ||
  relativePath.includes('.spec.') ||
  relativePath.includes('.stories.');

const getTagName = (node, sourceFile) => node.tagName.getText(sourceFile);

const getStaticString = (initializer) => {
  let value = ts.isJsxExpression(initializer) ? initializer.expression : initializer;
  while (value && ts.isParenthesizedExpression(value)) value = value.expression;
  return value && (ts.isStringLiteral(value) || ts.isNoSubstitutionTemplateLiteral(value))
    ? value.text
    : undefined;
};

const getAttributeValue = (attribute, sourceFile) => {
  if (!attribute.initializer) return undefined;
  const staticValue = getStaticString(attribute.initializer);
  if (staticValue !== undefined) return staticValue;
  return attribute.initializer.getText(sourceFile).replace(/^['"]|['"]$/g, '');
};

const getInputType = (element, sourceFile) => {
  const attributes = element.attributes.properties;
  const typeIndex = attributes.findLastIndex(
    (attribute) => ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === 'type',
  );
  if (typeIndex < 0) return undefined;
  // A later spread can change the type; do not infer its runtime value.
  if (attributes.slice(typeIndex + 1).some(ts.isJsxSpreadAttribute)) return undefined;
  const initializer = attributes[typeIndex].initializer;
  const type = initializer && getStaticString(initializer);
  return type?.toLowerCase();
};

const isLabelableControl = (element, sourceFile) => {
  const tag = getTagName(element, sourceFile);
  if (!labelableElements.has(tag)) return false;
  if (tag !== 'input') return true;
  return getInputType(element, sourceFile) !== 'hidden';
};

const requiresAccessibleName = (element, sourceFile) => {
  const tag = getTagName(element, sourceFile);
  if (!formControlElements.has(tag)) return false;
  if (tag !== 'input') return true;
  const type = getInputType(element, sourceFile);
  return type === undefined || !nonTextInputTypes.has(type);
};

const hasNonEmptyAttribute = (attributes, names, sourceFile) => {
  for (const attribute of attributes) {
    if (!ts.isJsxAttribute(attribute)) continue;
    if (!names.includes(attribute.name.getText(sourceFile))) continue;
    if (!attribute.initializer) continue;
    const staticValue = getStaticString(attribute.initializer);
    if (staticValue !== undefined) {
      if (staticValue.trim().length > 0) return true;
      continue;
    }
    // Dynamic JSX expression (e.g. aria-label={props.label}).
    if (ts.isJsxExpression(attribute.initializer) && attribute.initializer.expression) {
      return true;
    }
  }
  return false;
};

const hasExplicitAccessibleName = (element, sourceFile, labelForTargets, ancestorLabelFor) => {
  const attributes = element.attributes.properties;
  if (attributes.some(ts.isJsxSpreadAttribute)) return true;

  const isImageInput =
    getTagName(element, sourceFile) === 'input' && getInputType(element, sourceFile) === 'image';
  const nameAttributes = isImageInput
    ? ['aria-label', 'aria-labelledby', 'title', 'alt']
    : ['aria-label', 'aria-labelledby', 'title'];
  if (hasNonEmptyAttribute(attributes, nameAttributes, sourceFile)) {
    return true;
  }

  const idAttribute = attributes.find(
    (attribute) => ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === 'id',
  );
  const id = idAttribute ? getAttributeValue(idAttribute, sourceFile) : undefined;
  if (id !== undefined && id.trim().length > 0 && labelForTargets.has(id)) {
    return true;
  }

  if (ancestorLabelFor === null) {
    // Nested inside a <label> with no explicit for/htmlFor targeting elsewhere.
    return true;
  }
  if (ancestorLabelFor !== undefined && id !== undefined && ancestorLabelFor === id) {
    return true;
  }
  return false;
};

const hasLabelTarget = (element, sourceFile, labelableIds) => {
  const attributes = element.openingElement.attributes.properties;
  const forAttribute = attributes.find(
    (attribute) =>
      ts.isJsxAttribute(attribute) &&
      ['for', 'htmlFor'].includes(attribute.name.getText(sourceFile)),
  );
  if (forAttribute) {
    const target = getAttributeValue(forAttribute, sourceFile);
    return target !== undefined && labelableIds.has(target);
  }

  let containsLabelableElement = false;
  const visit = (node) => {
    if (
      (ts.isJsxElement(node) && isLabelableControl(node.openingElement, sourceFile)) ||
      (ts.isJsxSelfClosingElement(node) && isLabelableControl(node, sourceFile))
    ) {
      containsLabelableElement = true;
      return;
    }
    ts.forEachChild(node, visit);
  };
  element.children.forEach(visit);
  return containsLabelableElement;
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

  const labelableIds = new Set();
  const labelForTargets = new Set();
  const collectIdsAndTargets = (node) => {
    const element = ts.isJsxElement(node)
      ? node.openingElement
      : ts.isJsxSelfClosingElement(node)
        ? node
        : undefined;
    if (element) {
      if (isLabelableControl(element, sourceFile)) {
        const idAttribute = element.attributes.properties.find(
          (attribute) =>
            ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === 'id',
        );
        if (idAttribute) {
          const id = getAttributeValue(idAttribute, sourceFile);
          if (id !== undefined) labelableIds.add(id);
        }
      }
      if (getTagName(element, sourceFile) === 'label') {
        const forAttribute = element.attributes.properties.find(
          (attribute) =>
            ts.isJsxAttribute(attribute) &&
            ['for', 'htmlFor'].includes(attribute.name.getText(sourceFile)),
        );
        if (forAttribute) {
          const target = getAttributeValue(forAttribute, sourceFile);
          if (target !== undefined && target.trim().length > 0) labelForTargets.add(target);
        }
      }
    }
    ts.forEachChild(node, collectIdsAndTargets);
  };
  collectIdsAndTargets(sourceFile);

  const checkControlNames = !isTestOrStoryFile(relativePath);
  const unlabelledControls = [];

  const visit = (node, ancestorLabelFor) => {
    let nextAncestorLabelFor = ancestorLabelFor;
    if (ts.isJsxElement(node) && getTagName(node.openingElement, sourceFile) === 'label') {
      if (!hasLabelTarget(node, sourceFile, labelableIds)) {
        const position = sourceFile.getLineAndCharacterOfPosition(node.openingElement.getStart());
        diagnostics.push(
          `${relativePath}:${position.line + 1}:${position.character + 1} ` +
            'label must target an ID on a native labelable control or contain that control; hidden inputs are not labelable',
        );
      }
      const forAttribute = node.openingElement.attributes.properties.find(
        (attribute) =>
          ts.isJsxAttribute(attribute) &&
          ['for', 'htmlFor'].includes(attribute.name.getText(sourceFile)),
      );
      nextAncestorLabelFor = forAttribute
        ? (getAttributeValue(forAttribute, sourceFile) ?? '')
        : null;
    }

    if (checkControlNames) {
      const element = ts.isJsxElement(node)
        ? node.openingElement
        : ts.isJsxSelfClosingElement(node)
          ? node
          : undefined;
      if (
        element &&
        requiresAccessibleName(element, sourceFile) &&
        !hasExplicitAccessibleName(element, sourceFile, labelForTargets, ancestorLabelFor)
      ) {
        const position = sourceFile.getLineAndCharacterOfPosition(element.getStart(sourceFile));
        const tag = getTagName(element, sourceFile);
        unlabelledControls.push(
          `${relativePath}:${position.line + 1}:${position.character + 1} ` +
            `native <${tag}> must have an accessible name via <label>, aria-label, aria-labelledby, or title (placeholder alone is not an accessible name)`,
        );
      }
    }

    ts.forEachChild(node, (child) => visit(child, nextAncestorLabelFor));
  };
  visit(sourceFile, undefined);

  const allowedUnlabelled = PREEXISTING_UNLABELLED_CONTROL_LIMITS.get(relativePath) ?? 0;
  if (unlabelledControls.length > allowedUnlabelled) {
    diagnostics.push(...unlabelledControls);
  }
}

if (diagnostics.length > 0) {
  console.error('Form label audit failed:\n');
  diagnostics.forEach((diagnostic) => console.error(`- ${diagnostic}`));
  process.exit(1);
}

console.log(`Form label audit passed (${sourceFiles.length} TSX files checked).`);
