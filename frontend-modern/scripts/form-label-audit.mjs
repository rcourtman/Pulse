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
const dialogRoles = new Set(['dialog', 'alertdialog']);
const jsxUrlAttributes = new Set(['href', 'src', 'action', 'formAction', 'formaction']);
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

const isUnsafeTargetBlankAnchor = (element, sourceFile) => {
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

const hasJavascriptUrlScheme = (initializer) => {
  const staticValue = getStaticString(initializer);
  if (staticValue !== undefined) {
    // Browsers strip ASCII control chars and whitespace before parsing URL schemes.
    return /^javascript:/i.test(staticValue.replace(/[\u0000-\u0020]+/g, ''));
  }
  if (ts.isJsxExpression(initializer) && initializer.expression) {
    let expr = initializer.expression;
    while (ts.isParenthesizedExpression(expr)) expr = expr.expression;
    if (ts.isTemplateExpression(expr)) {
      return /^javascript:/i.test(expr.head.text.replace(/[\u0000-\u0020]+/g, ''));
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
  const iconNames = checkControlNames ? collectImportedIconNames(sourceFile) : new Set();
  const unlabelledControls = [];

  const visit = (node, ancestorLabelFor, inForm, interactiveAncestor) => {
    let nextAncestorLabelFor = ancestorLabelFor;
    let nextInForm = inForm;
    let nextInteractiveAncestor = interactiveAncestor;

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
    }

    if (checkControlNames) {
      const element = ts.isJsxElement(node)
        ? node.openingElement
        : ts.isJsxSelfClosingElement(node)
          ? node
          : undefined;
      if (element) {
        const tag = getTagName(element, sourceFile);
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

        if (interactiveAncestor && interactiveNestingTags.has(tag)) {
          diagnostics.push(
            `${location} ` +
              `native <${tag}> must not be nested inside <${interactiveAncestor}> (invalid HTML interactive nesting breaks keyboard and screen-reader activation)`,
          );
        }

        if (tag === 'button') {
          if (inForm && !hasExplicitTypeAttribute(element.attributes.properties, sourceFile)) {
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

        if (tag === 'a') {
          if (isInteractiveAnchor(element, sourceFile)) {
            const attributes = element.attributes.properties;
            const hasLabel =
              attributes.some(ts.isJsxSpreadAttribute) ||
              hasNonEmptyAttribute(
                attributes,
                ['aria-label', 'aria-labelledby', 'title'],
                sourceFile,
              );
            const hasChildName =
              ts.isJsxElement(node) &&
              node.children.some((child) =>
                nodeProvidesAccessibleName(child, sourceFile, iconNames),
              );
            if (!hasLabel && !hasChildName) {
              diagnostics.push(
                `${location} ` +
                  'native <a> must have visible link text or an accessible name via aria-label, aria-labelledby, or title',
              );
            }
          }
          if (isUnsafeTargetBlankAnchor(element, sourceFile)) {
            diagnostics.push(
              `${location} ` +
                'native <a target="_blank"> must include rel="noopener noreferrer" (or rel containing "noopener") to prevent reverse tabnabbing',
            );
          }
        }

        if (
          tag === 'img' &&
          !isAriaHiddenTrue(element.attributes.properties, sourceFile) &&
          !hasAltAttribute(element.attributes.properties, sourceFile)
        ) {
          diagnostics.push(
            `${location} ` +
              'native <img> must specify an alt attribute (use alt="" for decorative images) or aria-hidden="true"',
          );
        }

        if (
          tag === 'iframe' &&
          !isAriaHiddenTrue(element.attributes.properties, sourceFile) &&
          !element.attributes.properties.some(ts.isJsxSpreadAttribute) &&
          !hasNonEmptyAttribute(
            element.attributes.properties,
            ['title', 'aria-label', 'aria-labelledby'],
            sourceFile,
          )
        ) {
          diagnostics.push(
            `${location} ` +
              'native <iframe> must specify a non-empty title (or aria-label, aria-labelledby, or aria-hidden="true")',
          );
        }

        const roleValue = getStaticRole(element.attributes.properties, sourceFile);
        if (
          roleValue &&
          dialogRoles.has(roleValue) &&
          !isAriaHiddenTrue(element.attributes.properties, sourceFile) &&
          !element.attributes.properties.some(ts.isJsxSpreadAttribute) &&
          !hasNonEmptyAttribute(
            element.attributes.properties,
            ['aria-label', 'aria-labelledby', 'title'],
            sourceFile,
          )
        ) {
          diagnostics.push(
            `${location} ` +
              `element with role="${roleValue}" must have an accessible name via aria-label, aria-labelledby, or title`,
          );
        }

        for (const attribute of element.attributes.properties) {
          if (!ts.isJsxAttribute(attribute) || !attribute.initializer) continue;
          const attrName = attribute.name.getText(sourceFile);
          if (jsxUrlAttributes.has(attrName) && hasJavascriptUrlScheme(attribute.initializer)) {
            const attrPos = sourceFile.getLineAndCharacterOfPosition(
              attribute.getStart(sourceFile),
            );
            diagnostics.push(
              `${relativePath}:${attrPos.line + 1}:${attrPos.character + 1} ` +
                `JSX ${attrName} must not use a javascript: URL`,
            );
          }
        }
      }
    }

    ts.forEachChild(node, (child) =>
      visit(child, nextAncestorLabelFor, nextInForm, nextInteractiveAncestor),
    );
  };
  visit(sourceFile, undefined, false, undefined);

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
