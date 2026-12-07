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
const interactiveNestingTags = new Set(['button', 'a']);
const nestedInteractiveControlTags = new Set(['button', 'a', 'select', 'textarea', 'summary']);
const dialogRoles = new Set(['dialog', 'alertdialog']);
const ariaNamedWidgetRoles = new Set([
  'progressbar',
  'meter',
  'slider',
  'spinbutton',
  'tablist',
  'radiogroup',
]);
const targetBlankGuardedTags = new Set(['a', 'area', 'form']);
const jsxUrlAttributes = new Set([
  'href',
  'src',
  'action',
  'formAction',
  'formaction',
  'data',
  'xlink:href',
  'xlinkHref',
]);
const forbiddenSecurityTags = new Set(['script', 'object', 'embed', 'applet', 'base']);
const forbiddenMetaHttpEquiv = new Set([
  'refresh',
  'content-security-policy',
  'content-security-policy-report-only',
  'set-cookie',
]);
const forbiddenRawHtmlAttributes = new Set(['outerhtml', 'dangerouslysetinnerhtml']);
const nativeInteractiveButtonLinkTags = new Set(['button', 'a', 'input', 'summary']);
const keyboardHandlerAttributes = new Set(['onkeydown', 'onkeyup', 'onkeypress']);
const ariaSelectedRequiredRoles = new Set(['tab', 'option']);
const ariaCheckedRequiredRoles = new Set([
  'switch',
  'checkbox',
  'radio',
  'menuitemcheckbox',
  'menuitemradio',
]);
const nonTextVoidElements = new Set([
  'br',
  'circle',
  'ellipse',
  'hr',
  'i',
  'line',
  'path',
  'polygon',
  'polyline',
  'rect',
  'svg',
  'use',
  'wbr',
]);
const controlFlowComponents = new Set([
  'ErrorBoundary',
  'For',
  'Index',
  'Match',
  'Portal',
  'Show',
  'Suspense',
  'Switch',
]);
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

const getLastAttribute = (attributes, name, sourceFile) => {
  const index = attributes.findLastIndex(
    (attribute) => ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === name,
  );
  if (index < 0) return { attribute: undefined, overriddenBySpread: false };
  return {
    attribute: attributes[index],
    overriddenBySpread: attributes.slice(index + 1).some(ts.isJsxSpreadAttribute),
  };
};

const getInputType = (element, sourceFile) => {
  const { attribute, overriddenBySpread } = getLastAttribute(
    element.attributes.properties,
    'type',
    sourceFile,
  );
  if (!attribute || overriddenBySpread) return undefined;
  const type = attribute.initializer && getStaticString(attribute.initializer);
  return type?.toLowerCase();
};

const isAriaHiddenTrue = (attributes, sourceFile) => {
  const { attribute, overriddenBySpread } = getLastAttribute(attributes, 'aria-hidden', sourceFile);
  if (!attribute || overriddenBySpread) return false;
  if (!attribute.initializer) return true;
  const staticValue = getStaticString(attribute.initializer);
  if (staticValue !== undefined) return staticValue.trim().toLowerCase() === 'true';
  if (ts.isJsxExpression(attribute.initializer) && attribute.initializer.expression) {
    let expr = attribute.initializer.expression;
    while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
    return expr.kind === ts.SyntaxKind.TrueKeyword;
  }
  return false;
};

const collectImportedIconNames = (sourceFile) => {
  const iconNames = new Set(['svg']);
  for (const statement of sourceFile.statements) {
    if (!ts.isImportDeclaration(statement) || !ts.isStringLiteral(statement.moduleSpecifier)) {
      continue;
    }
    const moduleName = statement.moduleSpecifier.text;
    const isIconModule =
      moduleName === 'lucide-solid' ||
      /(?:^|\/)icons?(?:\/|$)/i.test(moduleName) ||
      /Icon(?:s)?(?:\.[a-z]+)?$/.test(moduleName);
    if (!isIconModule || !statement.importClause) continue;
    if (statement.importClause.name) {
      iconNames.add(statement.importClause.name.text);
    }
    const bindings = statement.importClause.namedBindings;
    if (bindings && ts.isNamedImports(bindings)) {
      for (const element of bindings.elements) {
        iconNames.add(element.name.text);
      }
    }
  }
  return iconNames;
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

const hasSvgTitleChild = (svgElement, sourceFile) =>
  svgElement.children.some((child) => {
    if (!ts.isJsxElement(child) || getTagName(child.openingElement, sourceFile) !== 'title') {
      return false;
    }
    return child.children.some(
      (grandchild) =>
        (ts.isJsxText(grandchild) && grandchild.text.trim().length > 0) ||
        (ts.isJsxExpression(grandchild) && Boolean(grandchild.expression)),
    );
  });

const isIconOnlyExpression = (expression, sourceFile, iconNames) => {
  let expr = expression;
  while (expr && ts.isParenthesizedExpression(expr)) expr = expr.expression;
  if (!expr) return true;
  if (
    expr.kind === ts.SyntaxKind.NullKeyword ||
    expr.kind === ts.SyntaxKind.UndefinedKeyword ||
    expr.kind === ts.SyntaxKind.FalseKeyword
  ) {
    return true;
  }
  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return expr.text.trim().length === 0;
  }
  if (ts.isConditionalExpression(expr)) {
    return (
      isIconOnlyExpression(expr.whenTrue, sourceFile, iconNames) &&
      isIconOnlyExpression(expr.whenFalse, sourceFile, iconNames)
    );
  }
  if (
    ts.isBinaryExpression(expr) &&
    expr.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken
  ) {
    return isIconOnlyExpression(expr.right, sourceFile, iconNames);
  }
  if (ts.isJsxElement(expr) || ts.isJsxSelfClosingElement(expr) || ts.isJsxFragment(expr)) {
    return !nodeProvidesAccessibleName(expr, sourceFile, iconNames);
  }
  return false;
};

const nodeProvidesAccessibleName = (node, sourceFile, iconNames) => {
  if (ts.isJsxText(node)) {
    return node.text.trim().length > 0;
  }
  if (ts.isJsxExpression(node)) {
    return node.expression ? !isIconOnlyExpression(node.expression, sourceFile, iconNames) : false;
  }
  if (ts.isJsxFragment(node)) {
    return node.children.some((child) => nodeProvidesAccessibleName(child, sourceFile, iconNames));
  }
  if (ts.isJsxSelfClosingElement(node)) {
    const attrs = node.attributes.properties;
    if (isAriaHiddenTrue(attrs, sourceFile)) return false;
    if (attrs.some(ts.isJsxSpreadAttribute)) return true;
    const tag = getTagName(node, sourceFile);
    if (tag === 'img') {
      return hasNonEmptyAttribute(
        attrs,
        ['alt', 'aria-label', 'aria-labelledby', 'title'],
        sourceFile,
      );
    }
    if (hasNonEmptyAttribute(attrs, ['aria-label', 'aria-labelledby', 'title'], sourceFile)) {
      return true;
    }
    if (iconNames.has(tag) || nonTextVoidElements.has(tag)) return false;
    // Unknown PascalCase components may render visible text internally.
    return /^[A-Z]/.test(tag) && !controlFlowComponents.has(tag);
  }
  if (ts.isJsxElement(node)) {
    const attrs = node.openingElement.attributes.properties;
    if (isAriaHiddenTrue(attrs, sourceFile)) return false;
    const tag = getTagName(node.openingElement, sourceFile);
    if (tag === 'svg') {
      return (
        hasNonEmptyAttribute(attrs, ['aria-label', 'aria-labelledby', 'title'], sourceFile) ||
        hasSvgTitleChild(node, sourceFile)
      );
    }
    if (iconNames.has(tag)) {
      return hasNonEmptyAttribute(attrs, ['aria-label', 'aria-labelledby', 'title'], sourceFile);
    }
    if (hasNonEmptyAttribute(attrs, ['aria-label', 'aria-labelledby', 'title'], sourceFile)) {
      return true;
    }
    if (tag === 'Show') {
      const { attribute: fallbackAttr } = getLastAttribute(attrs, 'fallback', sourceFile);
      if (
        fallbackAttr?.initializer &&
        ts.isJsxExpression(fallbackAttr.initializer) &&
        fallbackAttr.initializer.expression &&
        !isIconOnlyExpression(fallbackAttr.initializer.expression, sourceFile, iconNames)
      ) {
        return true;
      }
    }
    if (/^[A-Z]/.test(tag) && !controlFlowComponents.has(tag) && node.children.length === 0) {
      return true;
    }
    return node.children.some((child) => nodeProvidesAccessibleName(child, sourceFile, iconNames));
  }
  return false;
};

const isInteractiveAnchor = (element, sourceFile) =>
  element.attributes.properties.some(
    (attribute) =>
      ts.isJsxAttribute(attribute) &&
      ['href', 'onClick', 'tabIndex', 'tabindex'].includes(attribute.name.getText(sourceFile)),
  );

const validButtonTypes = new Set(['button', 'submit', 'reset']);

const hasExplicitTypeAttribute = (attributes, sourceFile) => {
  const { attribute, overriddenBySpread } = getLastAttribute(attributes, 'type', sourceFile);
  if (overriddenBySpread) return true;
  if (!attribute || !attribute.initializer) {
    return attributes.some(ts.isJsxSpreadAttribute);
  }
  const staticValue = getStaticString(attribute.initializer);
  if (staticValue !== undefined) {
    return validButtonTypes.has(staticValue.trim().toLowerCase());
  }
  return Boolean(ts.isJsxExpression(attribute.initializer) && attribute.initializer.expression);
};

const hasAltAttribute = (attributes, sourceFile) =>
  attributes.some(
    (attribute) =>
      ts.isJsxSpreadAttribute(attribute) ||
      (ts.isJsxAttribute(attribute) &&
        attribute.name.getText(sourceFile) === 'alt' &&
        attribute.initializer !== undefined),
  );

const isUnsafeTargetBlankElement = (element, sourceFile) => {
  const attributes = element.attributes.properties;
  const { attribute: targetAttr, overriddenBySpread: targetOverridden } = getLastAttribute(
    attributes,
    'target',
    sourceFile,
  );
  if (!targetAttr || targetOverridden || !targetAttr.initializer) return false;
  const targetValue = getStaticString(targetAttr.initializer);
  if (targetValue?.trim().toLowerCase() !== '_blank') return false;

  const { attribute: relAttr, overriddenBySpread: relOverridden } = getLastAttribute(
    attributes,
    'rel',
    sourceFile,
  );
  if (relOverridden) return false;
  if (!relAttr || !relAttr.initializer) {
    return !attributes.some(ts.isJsxSpreadAttribute);
  }
  const relValue = getStaticString(relAttr.initializer);
  if (relValue === undefined) {
    // Dynamic expression such as rel={getExternalTextLinkRel(...)}.
    return false;
  }
  return !/\bnoopener\b/i.test(relValue);
};

const getStaticRole = (attributes, sourceFile) => {
  const { attribute, overriddenBySpread } = getLastAttribute(attributes, 'role', sourceFile);
  if (!attribute || overriddenBySpread || !attribute.initializer) return undefined;
  return getStaticString(attribute.initializer)?.trim().toLowerCase();
};

const getStaticTabIndexNumber = (attributes, sourceFile) => {
  let index = -1;
  for (let i = attributes.length - 1; i >= 0; i -= 1) {
    const attribute = attributes[i];
    if (
      ts.isJsxAttribute(attribute) &&
      ['tabIndex', 'tabindex'].includes(attribute.name.getText(sourceFile))
    ) {
      index = i;
      break;
    }
  }
  if (index < 0) return { value: undefined, overriddenBySpread: false };
  const overriddenBySpread = attributes.slice(index + 1).some(ts.isJsxSpreadAttribute);
  const attribute = attributes[index];
  if (overriddenBySpread || !attribute.initializer) {
    return { value: undefined, overriddenBySpread };
  }
  const staticString = getStaticString(attribute.initializer);
  if (staticString !== undefined) {
    const trimmed = staticString.trim();
    if (/^[+-]?\d+$/.test(trimmed)) {
      return { value: Number.parseInt(trimmed, 10), overriddenBySpread: false };
    }
    return { value: undefined, overriddenBySpread: false };
  }
  if (!ts.isJsxExpression(attribute.initializer) || !attribute.initializer.expression) {
    return { value: undefined, overriddenBySpread: false };
  }
  let expr = attribute.initializer.expression;
  while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
  if (ts.isNumericLiteral(expr)) {
    return { value: Number.parseInt(expr.text, 10), overriddenBySpread: false };
  }
  if (ts.isPrefixUnaryExpression(expr) && ts.isNumericLiteral(expr.operand)) {
    const num = Number.parseInt(expr.operand.text, 10);
    if (expr.operator === ts.SyntaxKind.MinusToken) {
      return { value: -num, overriddenBySpread: false };
    }
    if (expr.operator === ts.SyntaxKind.PlusToken) {
      return { value: num, overriddenBySpread: false };
    }
  }
  return { value: undefined, overriddenBySpread: false };
};

const hasDisabledAttribute = (attributes, sourceFile) => {
  const { attribute, overriddenBySpread } = getLastAttribute(attributes, 'disabled', sourceFile);
  if (overriddenBySpread) return true;
  if (!attribute) return false;
  if (!attribute.initializer) return true;
  if (ts.isJsxExpression(attribute.initializer) && attribute.initializer.expression) {
    let expr = attribute.initializer.expression;
    while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
    if (expr.kind === ts.SyntaxKind.FalseKeyword) return false;
  }
  return true;
};

const isNativelyFocusableElement = (element, sourceFile) => {
  const tag = getTagName(element, sourceFile);
  if (
    tag === 'button' ||
    tag === 'select' ||
    tag === 'textarea' ||
    tag === 'summary' ||
    tag === 'iframe'
  ) {
    return true;
  }
  if (tag === 'input') return getInputType(element, sourceFile) !== 'hidden';
  if (tag === 'a' || tag === 'area') {
    return element.attributes.properties.some(
      (attribute) => ts.isJsxAttribute(attribute) && attribute.name.getText(sourceFile) === 'href',
    );
  }
  return false;
};

const hasExplicitTabIndex = (attributes, sourceFile) => {
  let index = -1;
  for (let i = attributes.length - 1; i >= 0; i -= 1) {
    const attribute = attributes[i];
    if (
      ts.isJsxAttribute(attribute) &&
      ['tabIndex', 'tabindex'].includes(attribute.name.getText(sourceFile))
    ) {
      index = i;
      break;
    }
  }
  if (index < 0) return false;
  const attribute = attributes[index];
  if (!attribute.initializer) return false;
  const staticValue = getStaticString(attribute.initializer);
  if (staticValue !== undefined) {
    return /^[+-]?\d+$/.test(staticValue.trim());
  }
  if (ts.isJsxExpression(attribute.initializer) && attribute.initializer.expression) {
    let expr = attribute.initializer.expression;
    while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
    return expr.kind !== ts.SyntaxKind.UndefinedKeyword && expr.kind !== ts.SyntaxKind.NullKeyword;
  }
  return false;
};

const hasKeyboardHandler = (attributes, sourceFile) =>
  attributes.some(
    (attribute) =>
      ts.isJsxAttribute(attribute) &&
      keyboardHandlerAttributes.has(attribute.name.getText(sourceFile).toLowerCase()) &&
      Boolean(attribute.initializer),
  );

const getMetaHttpEquiv = (attributes, sourceFile) => {
  let index = -1;
  for (let i = attributes.length - 1; i >= 0; i -= 1) {
    const attribute = attributes[i];
    if (
      ts.isJsxAttribute(attribute) &&
      ['http-equiv', 'httpequiv'].includes(attribute.name.getText(sourceFile).toLowerCase())
    ) {
      index = i;
      break;
    }
  }
  if (index < 0) return undefined;
  const attribute = attributes[index];
  if (!attribute.initializer) return undefined;
  return getStaticString(attribute.initializer)?.trim().toLowerCase();
};

const getDangerousUrlScheme = (initializer) => {
  const inspectText = (rawText) => {
    // Browsers strip ASCII control chars and whitespace before parsing URL schemes.
    const normalized = rawText.replace(/[\u0000-\u0020]+/g, '').toLowerCase();
    if (normalized.startsWith('javascript:')) return 'javascript:';
    if (normalized.startsWith('vbscript:')) return 'vbscript:';
    if (normalized.startsWith('data:')) return 'data:';
    return null;
  };
  const staticValue = getStaticString(initializer);
  if (staticValue !== undefined) {
    return inspectText(staticValue);
  }
  if (ts.isJsxExpression(initializer) && initializer.expression) {
    let expr = initializer.expression;
    while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
    if (ts.isTemplateExpression(expr)) {
      return inspectText(expr.head.text);
    }
  }
  return null;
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
  const iconNames = checkControlNames ? collectImportedIconNames(sourceFile) : new Set();
  const unlabelledControls = [];

  const visit = (node, ancestorLabelFor, inForm, interactiveAncestor, hiddenAncestor) => {
    let nextAncestorLabelFor = ancestorLabelFor;
    let nextInForm = inForm;
    let nextInteractiveAncestor = interactiveAncestor;
    let nextHiddenAncestor = hiddenAncestor;

    if (ts.isJsxElement(node)) {
      const openingTag = getTagName(node.openingElement, sourceFile);
      if (openingTag === 'label') {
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
      } else if (openingTag === 'form') {
        nextInForm = true;
      }
      if (interactiveNestingTags.has(openingTag)) {
        nextInteractiveAncestor = openingTag;
      }
      if (isAriaHiddenTrue(node.openingElement.attributes.properties, sourceFile)) {
        nextHiddenAncestor = true;
      }
    }

    if (checkControlNames) {
      const element = ts.isJsxElement(node)
        ? node.openingElement
        : ts.isJsxSelfClosingElement(node)
          ? node
          : undefined;
      if (element) {
        const tag = getTagName(element, sourceFile);
        const attributes = element.attributes.properties;
        const position = sourceFile.getLineAndCharacterOfPosition(element.getStart(sourceFile));
        const location = `${relativePath}:${position.line + 1}:${position.character + 1}`;

        if (
          requiresAccessibleName(element, sourceFile) &&
          !hasExplicitAccessibleName(element, sourceFile, labelForTargets, ancestorLabelFor)
        ) {
          unlabelledControls.push(
            `${location} ` +
              `native <${tag}> must have an accessible name via <label>, aria-label, aria-labelledby, or title (placeholder alone is not an accessible name)`,
          );
        }

        const roleValue = getStaticRole(attributes, sourceFile);
        if (interactiveAncestor) {
          const isNestedInteractiveNative =
            nestedInteractiveControlTags.has(tag) ||
            (tag === 'input' && getInputType(element, sourceFile) !== 'hidden');
          if (isNestedInteractiveNative) {
            diagnostics.push(
              `${location} ` +
                `native <${tag}> must not be nested inside <${interactiveAncestor}> (invalid HTML interactive nesting breaks keyboard and screen-reader activation)`,
            );
          } else if (
            (roleValue === 'button' || roleValue === 'link') &&
            /^[a-z]/.test(tag) &&
            !isAriaHiddenTrue(attributes, sourceFile)
          ) {
            diagnostics.push(
              `${location} ` +
                `interactive <${tag} role="${roleValue}"> must not be nested inside <${interactiveAncestor}> (invalid HTML interactive nesting breaks keyboard and screen-reader activation)`,
            );
          }
        }

        if (tag === 'button') {
          if (inForm && !hasExplicitTypeAttribute(attributes, sourceFile)) {
            diagnostics.push(
              `${location} ` +
                'native <button> inside <form> must specify an explicit type ("button", "submit", or "reset") to avoid unintended form submission',
            );
          }
          const hasLabel = hasExplicitAccessibleName(
            element,
            sourceFile,
            labelForTargets,
            ancestorLabelFor,
          );
          const hasChildName =
            ts.isJsxElement(node) &&
            node.children.some((child) => nodeProvidesAccessibleName(child, sourceFile, iconNames));
          if (!hasLabel && !hasChildName) {
            diagnostics.push(
              `${location} ` +
                'native <button> must have visible text or an accessible name via <label>, aria-label, aria-labelledby, or title',
            );
          }
        }

        if (tag === 'a' && isInteractiveAnchor(element, sourceFile)) {
          const hasLabel =
            attributes.some(ts.isJsxSpreadAttribute) ||
            hasNonEmptyAttribute(
              attributes,
              ['aria-label', 'aria-labelledby', 'title'],
              sourceFile,
            );
          const hasChildName =
            ts.isJsxElement(node) &&
            node.children.some((child) => nodeProvidesAccessibleName(child, sourceFile, iconNames));
          if (!hasLabel && !hasChildName) {
            diagnostics.push(
              `${location} ` +
                'native <a> must have visible link text or an accessible name via aria-label, aria-labelledby, or title',
            );
          }
        }

        if (targetBlankGuardedTags.has(tag) && isUnsafeTargetBlankElement(element, sourceFile)) {
          diagnostics.push(
            `${location} ` +
              `native <${tag} target="_blank"> must include rel="noopener noreferrer" (or rel containing "noopener") to prevent reverse tabnabbing`,
          );
        }

        if (
          tag === 'img' &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !hasAltAttribute(attributes, sourceFile)
        ) {
          diagnostics.push(
            `${location} ` +
              'native <img> must specify an alt attribute (use alt="" for decorative images) or aria-hidden="true"',
          );
        }

        if (tag === 'iframe') {
          if (
            !isAriaHiddenTrue(attributes, sourceFile) &&
            !attributes.some(ts.isJsxSpreadAttribute) &&
            !hasNonEmptyAttribute(
              attributes,
              ['title', 'aria-label', 'aria-labelledby'],
              sourceFile,
            )
          ) {
            diagnostics.push(
              `${location} ` +
                'native <iframe> must specify a non-empty title (or aria-label, aria-labelledby, or aria-hidden="true")',
            );
          }
          for (const attribute of attributes) {
            if (
              ts.isJsxAttribute(attribute) &&
              attribute.name.getText(sourceFile).toLowerCase() === 'srcdoc'
            ) {
              const attrPos = sourceFile.getLineAndCharacterOfPosition(
                attribute.getStart(sourceFile),
              );
              diagnostics.push(
                `${relativePath}:${attrPos.line + 1}:${attrPos.character + 1} ` +
                  'native <iframe> must not use srcDoc/srcdoc (injects raw HTML); render sanitized content or a dedicated route instead',
              );
            }
          }
        }

        if (forbiddenSecurityTags.has(tag)) {
          diagnostics.push(
            `${location} ` +
              `native <${tag}> is forbidden in production UI source (plugin or CSP base-uri risk)`,
          );
        }

        if (tag === 'meta') {
          const httpEquiv = getMetaHttpEquiv(attributes, sourceFile);
          if (httpEquiv && forbiddenMetaHttpEquiv.has(httpEquiv)) {
            diagnostics.push(
              `${location} ` +
                `native <meta http-equiv="${httpEquiv}"> is forbidden in production UI source (CSP/redirect risk)`,
            );
          }
        }

        if (
          tag === 'svg' &&
          roleValue === 'img' &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !attributes.some(ts.isJsxSpreadAttribute)
        ) {
          const hasName =
            hasNonEmptyAttribute(
              attributes,
              ['aria-label', 'aria-labelledby', 'title'],
              sourceFile,
            ) ||
            (ts.isJsxElement(node) && hasSvgTitleChild(node, sourceFile));
          if (!hasName) {
            diagnostics.push(
              `${location} ` +
                'native <svg role="img"> must have an accessible name via aria-label, aria-labelledby, title, or a <title> child (or use aria-hidden="true" for decorative icons)',
            );
          }
        }

        if (
          roleValue &&
          (dialogRoles.has(roleValue) || ariaNamedWidgetRoles.has(roleValue)) &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !attributes.some(ts.isJsxSpreadAttribute) &&
          !hasNonEmptyAttribute(attributes, ['aria-label', 'aria-labelledby', 'title'], sourceFile)
        ) {
          diagnostics.push(
            `${location} ` +
              `element with role="${roleValue}" must have an accessible name via aria-label, aria-labelledby, or title`,
          );
        }

        if (
          (roleValue === 'button' || roleValue === 'link') &&
          /^[a-z]/.test(tag) &&
          !nativeInteractiveButtonLinkTags.has(tag) &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !attributes.some(ts.isJsxSpreadAttribute)
        ) {
          if (
            !hasExplicitTabIndex(attributes, sourceFile) ||
            !hasKeyboardHandler(attributes, sourceFile)
          ) {
            diagnostics.push(
              `${location} ` +
                `non-native <${tag} role="${roleValue}"> must include tabIndex and a keyboard handler (onKeyDown/onKeyUp) for keyboard accessibility (WCAG 2.1.1); prefer a native <button> or <a>`,
            );
          }
          const hasRoleLabel = hasNonEmptyAttribute(
            attributes,
            ['aria-label', 'aria-labelledby', 'title'],
            sourceFile,
          );
          const hasRoleChildName =
            ts.isJsxElement(node) &&
            node.children.some((child) => nodeProvidesAccessibleName(child, sourceFile, iconNames));
          if (!hasRoleLabel && !hasRoleChildName) {
            diagnostics.push(
              `${location} ` +
                `non-native <${tag} role="${roleValue}"> must have visible text or an accessible name via aria-label, aria-labelledby, or title`,
            );
          }
        }

        if (
          roleValue &&
          ariaSelectedRequiredRoles.has(roleValue) &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !attributes.some(ts.isJsxSpreadAttribute) &&
          !hasNonEmptyAttribute(attributes, ['aria-selected'], sourceFile)
        ) {
          diagnostics.push(
            `${location} ` +
              `element with role="${roleValue}" must specify aria-selected (WCAG 4.1.2)`,
          );
        }

        if (
          roleValue &&
          ariaCheckedRequiredRoles.has(roleValue) &&
          !isAriaHiddenTrue(attributes, sourceFile) &&
          !attributes.some(ts.isJsxSpreadAttribute) &&
          !hasNonEmptyAttribute(attributes, ['aria-checked'], sourceFile)
        ) {
          diagnostics.push(
            `${location} ` +
              `element with role="${roleValue}" must specify aria-checked (WCAG 4.1.2)`,
          );
        }

        const effectiveHidden = hiddenAncestor || isAriaHiddenTrue(attributes, sourceFile);
        if (effectiveHidden) {
          const hasSpread = attributes.some(ts.isJsxSpreadAttribute);
          const tabIndex = getStaticTabIndexNumber(attributes, sourceFile);
          const focusableByTabIndex =
            !tabIndex.overriddenBySpread && tabIndex.value !== undefined && tabIndex.value >= 0;
          const nativelyFocusable =
            !hasSpread &&
            isNativelyFocusableElement(element, sourceFile) &&
            !hasDisabledAttribute(attributes, sourceFile) &&
            tabIndex.value !== -1;
          if (focusableByTabIndex || nativelyFocusable) {
            diagnostics.push(
              `${location} ` +
                `focusable <${tag}> must not be aria-hidden="true" or nested inside an aria-hidden="true" ancestor (WCAG 4.1.2); remove aria-hidden, disable the control, or set tabIndex={-1}`,
            );
          }
        }

        for (const attribute of attributes) {
          if (!ts.isJsxAttribute(attribute)) continue;
          const attrName = attribute.name.getText(sourceFile);
          if (forbiddenRawHtmlAttributes.has(attrName.toLowerCase())) {
            const attrPos = sourceFile.getLineAndCharacterOfPosition(
              attribute.getStart(sourceFile),
            );
            diagnostics.push(
              `${relativePath}:${attrPos.line + 1}:${attrPos.character + 1} ` +
                `JSX ${attrName} must not be used in production UI source (raw HTML injection sink)`,
            );
            continue;
          }
          if (!attribute.initializer) continue;
          if (jsxUrlAttributes.has(attrName)) {
            const dangerousScheme = getDangerousUrlScheme(attribute.initializer);
            if (dangerousScheme) {
              const attrPos = sourceFile.getLineAndCharacterOfPosition(
                attribute.getStart(sourceFile),
              );
              diagnostics.push(
                `${relativePath}:${attrPos.line + 1}:${attrPos.character + 1} ` +
                  `JSX ${attrName} must not use a ${dangerousScheme} URL`,
              );
            }
          }
        }
      }
    }

    ts.forEachChild(node, (child) =>
      visit(child, nextAncestorLabelFor, nextInForm, nextInteractiveAncestor, nextHiddenAncestor),
    );
  };
  visit(sourceFile, undefined, false, undefined, false);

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
