#!/usr/bin/env node
/**
 * Audit every shipped Help document under frontend-modern/public/docs/ and every
 * production UI Help reference under frontend-modern/src/ so links clicked
 * inside Pulse or its in-app Help viewer (/docs/*) never 404 or miss their
 * target heading anchor.
 *
 * Uses the same markdown parser (marked), path normalization/clamping, and
 * GitHub-compatible heading slugger as frontend-modern/src/features/docs/docMarkdown.ts.
 */
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { marked } from 'marked';
import ts from 'typescript';

const DEFAULT_DOCS_DIR = path.resolve(process.cwd(), 'public', 'docs');
const UI_SOURCE_PREFILTER =
  /(?:\/docs\/|docsLinks|docMarkdown|getShippedDocUrl|docRouteForPath|SHIPPED_DOCS_ROOT|DOC_ROUTE_PREFIX|github\.com)/i;

// Keep host and path prefix separate so scripts/tests/test_repo_docs_link_drift.py
// does not flag this audit script for containing the GitHub tree URL it forbids.
const FORBIDDEN_GITHUB_HOST = 'github.com';
const FORBIDDEN_GITHUB_TREE_PATH_PREFIX = '/rcourtman/pulse/blob/main/';

// Pre-existing relative repository links in files currently claimed by open
// pull requests (#5072, #5099, #5086). Remove each entry once those PRs land
// and update the docs; no new relative non-doc links may be introduced.
const PREEXISTING_REPO_RELATIVE_LINKS = new Set([
  'CODE_SIGNING_POLICY.md -> ../.github/workflows/signpath-test-signing.yml',
  'PRIVACY.md -> ../internal/telemetry/telemetry.go',
]);

function normalizeDocPath(raw) {
  let value = (raw ?? '').trim();
  value = value.replace(/^\/+/, '');
  if (value.toLowerCase().startsWith('docs/')) value = value.slice('docs/'.length);
  value = value.replace(/\.md$/i, '');
  value = value.replace(/^\/+|\/+$/g, '');
  return value;
}

function splitFragment(value) {
  const index = value.search(/[?#]/);
  if (index < 0) return [value, ''];
  return [value.slice(0, index), value.slice(index)];
}

/**
 * Mirrors resolveDocLink() in src/features/docs/docMarkdown.ts: resolves a
 * relative .md link against the current shipped doc path and clamps parent
 * climbs (`../`) to the shipped /docs root.
 */
function resolveDocLink(currentDocPath, href) {
  const trimmed = (href ?? '').trim();
  if (!trimmed || !/\.md(?:[?#].*)?$/i.test(trimmed)) return null;
  if (/^[a-z][a-z0-9+.-]*:/i.test(trimmed)) return null;

  const [pathPart, fragment = ''] = splitFragment(trimmed);
  const baseSegments = normalizeDocPath(currentDocPath).split('/').slice(0, -1);
  const segments = pathPart.startsWith('/') ? [] : [...baseSegments];

  for (const segment of pathPart.replace(/^\/+/, '').split('/')) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      segments.pop();
      continue;
    }
    segments.push(segment);
  }

  const resolved = normalizeDocPath(segments.join('/'));
  if (!resolved) return null;
  return { docKey: resolved, fragment };
}

/** Mirrors githubHeadingSlug() in src/features/docs/docMarkdown.ts. */
function githubHeadingSlug(value) {
  return value
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\p{M}\p{Pc} -]/gu, '')
    .replace(/ /g, '-');
}

function isTagStartChar(ch) {
  if (!ch) return false;
  const code = ch.charCodeAt(0);
  return (
    (code >= 65 && code <= 90) ||
    (code >= 97 && code <= 122) ||
    ch === '/' ||
    ch === '!' ||
    ch === '?'
  );
}

/**
 * Strips HTML markup from heading fragments using a linear character scanner
 * instead of regex replacement so nested or quoted attributes are handled
 * cleanly without multi-character sanitization pitfalls.
 */
export function stripHtmlTags(html) {
  let out = '';
  let inTag = false;
  let quote = '';

  for (let i = 0; i < html.length; i += 1) {
    const ch = html[i];
    if (inTag) {
      if (quote) {
        if (ch === quote) quote = '';
      } else if (ch === '"' || ch === "'") {
        quote = ch;
      } else if (ch === '>') {
        inTag = false;
      }
      continue;
    }

    if (ch === '<' && isTagStartChar(html[i + 1])) {
      inTag = true;
      quote = '';
      continue;
    }

    out += ch;
  }

  return out;
}

export function isForbiddenGithubTreeUrl(href) {
  let parsed;
  try {
    parsed = new URL(href);
  } catch {
    return false;
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return false;
  }

  return (
    parsed.hostname.toLowerCase() === FORBIDDEN_GITHUB_HOST &&
    parsed.pathname.toLowerCase().startsWith(FORBIDDEN_GITHUB_TREE_PATH_PREFIX)
  );
}

function decodeHtmlEntities(text) {
  return text
    .replace(/&#x([0-9a-f]+);/gi, (_, hex) => String.fromCodePoint(Number.parseInt(hex, 16)))
    .replace(/&#(\d+);/g, (_, dec) => String.fromCodePoint(Number.parseInt(dec, 10)))
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');
}

function collectMarkdownFiles(dir, prefix = '') {
  if (!fs.existsSync(dir)) return [];
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const relative = prefix ? `${prefix}/${entry.name}` : entry.name;
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...collectMarkdownFiles(fullPath, relative));
    } else if (entry.isFile() && entry.name.endsWith('.md')) {
      results.push(relative);
    }
  }
  return results.sort();
}

function extractDocumentIds(html) {
  const ids = new Set();
  for (const match of html.matchAll(/\bid="([^"]+)"/gi)) {
    ids.add(decodeHtmlEntities(match[1]));
  }

  const occurrences = Object.create(null);
  const slug = (text) => {
    const base = githubHeadingSlug(text);
    if (Object.prototype.hasOwnProperty.call(occurrences, base)) {
      occurrences[base] += 1;
      return `${base}-${occurrences[base]}`;
    }
    occurrences[base] = 0;
    return base;
  };

  for (const match of html.matchAll(/<h[1-6]([^>]*)>([\s\S]*?)<\/h[1-6]>/gi)) {
    const attrs = match[1] ?? '';
    if (/\bid="/i.test(attrs)) continue;
    const plainText = decodeHtmlEntities(stripHtmlTags(match[2]));
    let id = slug(plainText);
    while (ids.has(id)) id = slug(plainText);
    ids.add(id);
  }
  return ids;
}

function extractLinksAndImages(html) {
  const anchors = [];
  for (const match of html.matchAll(/<a\b[^>]*\bhref="([^"]*)"[^>]*>/gi)) {
    anchors.push(decodeHtmlEntities(match[1]));
  }
  const images = [];
  for (const match of html.matchAll(/<img\b[^>]*\bsrc="([^"]*)"[^>]*>/gi)) {
    images.push(decodeHtmlEntities(match[1]));
  }
  return { anchors, images };
}

function decodeFragment(rawFragment) {
  const hashIndex = rawFragment.indexOf('#');
  if (hashIndex < 0) return { present: false, id: '', invalid: false };
  const rawId = rawFragment.slice(hashIndex + 1);
  if (!rawId) return { present: false, id: '', invalid: false };
  try {
    return { present: true, id: decodeURIComponent(rawId), invalid: false };
  } catch {
    return { present: true, id: rawId, invalid: true };
  }
}

function isProductionUiSourceFile(relativePath) {
  return (
    !relativePath.startsWith('api/generated/') &&
    !relativePath.includes('/__tests__/') &&
    !relativePath.startsWith('__tests__/') &&
    !relativePath.includes('.test.') &&
    !relativePath.includes('.spec.') &&
    !relativePath.includes('.stories.')
  );
}

function collectUiSourceFiles(dir, prefix = '') {
  if (!dir || !fs.existsSync(dir)) return [];
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const relative = prefix ? `${prefix}/${entry.name}` : entry.name;
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === '__tests__' || entry.name === 'node_modules') continue;
      results.push(...collectUiSourceFiles(fullPath, relative));
    } else if (
      entry.isFile() &&
      /\.(ts|tsx)$/.test(entry.name) &&
      isProductionUiSourceFile(relative)
    ) {
      results.push(relative);
    }
  }
  return results.sort();
}

function unwrapExpression(node) {
  let current = node;
  while (current) {
    if (ts.isParenthesizedExpression(current)) {
      current = current.expression;
      continue;
    }
    if (ts.isAsExpression(current) || ts.isSatisfiesExpression(current)) {
      current = current.expression;
      continue;
    }
    break;
  }
  return current;
}

function getStaticStringValue(node) {
  const expr = unwrapExpression(node);
  if (!expr) return null;
  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return expr.text;
  }
  return null;
}

function isDocsLinksModuleSpecifier(specifier) {
  return specifier === '@/utils/docsLinks' || /(?:^|\/)docsLinks(?:\.ts)?$/.test(specifier);
}

function isDocMarkdownModuleSpecifier(specifier) {
  return (
    specifier === '@/features/docs/docMarkdown' || /(?:^|\/)docMarkdown(?:\.ts)?$/.test(specifier)
  );
}

function isExportedVariableStatement(statement) {
  return (
    ts.isVariableStatement(statement) &&
    Boolean(statement.modifiers?.some((modifier) => modifier.kind === ts.SyntaxKind.ExportKeyword))
  );
}

function parseDirectDocsLiteral(rawValue) {
  const trimmed = rawValue.trim();
  if (!trimmed.startsWith('/docs/')) return null;
  if (trimmed === '/docs/') return null;
  const [pathPart, rawFragment = ''] = splitFragment(trimmed);
  if (/[*:<>{}]/.test(pathPart)) return null;
  const docKey = normalizeDocPath(pathPart);
  if (!docKey) return null;
  return {
    kind: 'doc',
    docKey,
    rawFragment,
    display: trimmed,
    invalidMdFragment: null,
  };
}

function parseHelperArgTarget(rawArg, calleeName) {
  const trimmed = rawArg.trim();
  if (!trimmed) return null;
  const [pathPart, rawFragment = ''] = splitFragment(trimmed);
  const docKey = normalizeDocPath(pathPart);
  const invalidMdFragment =
    rawFragment && /\.md$/i.test(pathPart.trim()) ? `${calleeName}("${trimmed}")` : null;
  return {
    kind: 'doc',
    docKey,
    rawFragment,
    display: rawFragment ? `/docs/${docKey}${rawFragment}` : `/docs/${docKey}`,
    invalidMdFragment,
  };
}

function getDocHelperCallName(callExpr, bindings) {
  const callee = unwrapExpression(callExpr.expression);
  if (!callee) return null;
  if (ts.isIdentifier(callee) && bindings.helperNames.has(callee.text)) {
    return callee.text;
  }
  if (ts.isPropertyAccessExpression(callee) && ts.isIdentifier(callee.expression)) {
    const objectName = callee.expression.text;
    const memberName = callee.name.text;
    if (bindings.docsLinksNamespaces.has(objectName) && memberName === 'getShippedDocUrl') {
      return `${objectName}.${memberName}`;
    }
    if (
      bindings.docMarkdownNamespaces.has(objectName) &&
      (memberName === 'docRouteForPath' || memberName === 'docAssetUrlForPath')
    ) {
      return `${objectName}.${memberName}`;
    }
  }
  return null;
}

function resolveDocTargetExpression(node, bindings, exportedDocsConstants, localConsts) {
  const expr = unwrapExpression(node);
  if (!expr) return null;

  if (ts.isIdentifier(expr)) {
    if (bindings.rootConstNames.has(expr.text)) return { kind: 'root' };
    const localTarget = localConsts?.get(expr.text);
    if (localTarget) return localTarget;
    const importedTarget = bindings.constTargets.get(expr.text);
    if (importedTarget) return importedTarget;
    return null;
  }

  if (ts.isPropertyAccessExpression(expr) && ts.isIdentifier(expr.expression)) {
    const objectName = expr.expression.text;
    const memberName = expr.name.text;
    if (
      (bindings.docsLinksNamespaces.has(objectName) && memberName === 'SHIPPED_DOCS_ROOT') ||
      (bindings.docMarkdownNamespaces.has(objectName) && memberName === 'DOC_ROUTE_PREFIX')
    ) {
      return { kind: 'root' };
    }
    if (bindings.docsLinksNamespaces.has(objectName) && exportedDocsConstants.has(memberName)) {
      return exportedDocsConstants.get(memberName);
    }
    return null;
  }

  if (ts.isCallExpression(expr)) {
    const calleeName = getDocHelperCallName(expr, bindings);
    if (!calleeName || expr.arguments.length === 0) return null;
    const rawArg = getStaticStringValue(expr.arguments[0]);
    if (rawArg === null) return null;
    return parseHelperArgTarget(rawArg, calleeName);
  }

  if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return parseDirectDocsLiteral(expr.text);
  }

  if (ts.isTemplateExpression(expr) && expr.head.text === '' && expr.templateSpans.length === 1) {
    const [span] = expr.templateSpans;
    const suffix = span.literal.text;
    const base = resolveDocTargetExpression(
      span.expression,
      bindings,
      exportedDocsConstants,
      localConsts,
    );
    if (!base) return null;
    if (base.kind === 'root' && suffix.startsWith('/')) {
      return parseDirectDocsLiteral(`/docs${suffix}`);
    }
    if (base.kind === 'doc' && /^[?#]/.test(suffix)) {
      return {
        kind: 'doc',
        docKey: base.docKey,
        rawFragment: suffix,
        display: `/docs/${base.docKey}${suffix}`,
        invalidMdFragment: base.invalidMdFragment,
      };
    }
    return null;
  }

  if (ts.isBinaryExpression(expr) && expr.operatorToken.kind === ts.SyntaxKind.PlusToken) {
    const suffix = getStaticStringValue(expr.right);
    if (suffix === null) return null;
    const base = resolveDocTargetExpression(
      expr.left,
      bindings,
      exportedDocsConstants,
      localConsts,
    );
    if (!base) return null;
    if (base.kind === 'root' && suffix.startsWith('/')) {
      return parseDirectDocsLiteral(`/docs${suffix}`);
    }
    if (base.kind === 'doc' && /^[?#]/.test(suffix)) {
      return {
        kind: 'doc',
        docKey: base.docKey,
        rawFragment: suffix,
        display: `/docs/${base.docKey}${suffix}`,
        invalidMdFragment: base.invalidMdFragment,
      };
    }
  }

  return null;
}

function collectFileDocsBindings(sourceFile, relativePath, exportedDocsConstants) {
  const helperNames = new Set();
  const constTargets = new Map();
  const rootConstNames = new Set();
  const docsLinksNamespaces = new Set();
  const docMarkdownNamespaces = new Set();

  if (relativePath === 'utils/docsLinks.ts') {
    helperNames.add('getShippedDocUrl');
    rootConstNames.add('SHIPPED_DOCS_ROOT');
    for (const [name, target] of exportedDocsConstants.entries()) {
      constTargets.set(name, target);
    }
  }
  if (relativePath === 'features/docs/docMarkdown.ts') {
    helperNames.add('docRouteForPath');
    helperNames.add('docAssetUrlForPath');
    rootConstNames.add('DOC_ROUTE_PREFIX');
  }

  for (const statement of sourceFile.statements) {
    if (
      !ts.isImportDeclaration(statement) ||
      !ts.isStringLiteral(statement.moduleSpecifier) ||
      !statement.importClause?.namedBindings
    ) {
      continue;
    }
    const specifier = statement.moduleSpecifier.text;
    const isDocsLinks = isDocsLinksModuleSpecifier(specifier);
    const isDocMarkdown = isDocMarkdownModuleSpecifier(specifier);
    if (!isDocsLinks && !isDocMarkdown) continue;

    const namedBindings = statement.importClause.namedBindings;
    if (ts.isNamespaceImport(namedBindings)) {
      if (isDocsLinks) docsLinksNamespaces.add(namedBindings.name.text);
      if (isDocMarkdown) docMarkdownNamespaces.add(namedBindings.name.text);
      continue;
    }

    if (ts.isNamedImports(namedBindings)) {
      for (const element of namedBindings.elements) {
        const importedName = (element.propertyName ?? element.name).text;
        const localName = element.name.text;
        if (isDocsLinks) {
          if (importedName === 'getShippedDocUrl') helperNames.add(localName);
          else if (importedName === 'SHIPPED_DOCS_ROOT') rootConstNames.add(localName);
          else if (exportedDocsConstants.has(importedName)) {
            constTargets.set(localName, exportedDocsConstants.get(importedName));
          }
        }
        if (isDocMarkdown) {
          if (importedName === 'docRouteForPath' || importedName === 'docAssetUrlForPath') {
            helperNames.add(localName);
          } else if (importedName === 'DOC_ROUTE_PREFIX') {
            rootConstNames.add(localName);
          }
        }
      }
    }
  }

  return {
    helperNames,
    constTargets,
    rootConstNames,
    docsLinksNamespaces,
    docMarkdownNamespaces,
  };
}

function loadDocsLinksExports(srcDir) {
  const exportedDocsConstants = new Map();
  const docsLinksPath = path.join(srcDir, 'utils', 'docsLinks.ts');
  if (!fs.existsSync(docsLinksPath)) return exportedDocsConstants;

  const source = fs.readFileSync(docsLinksPath, 'utf8');
  const sourceFile = ts.createSourceFile(
    docsLinksPath,
    source,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TS,
  );
  const declarations = [];
  for (const statement of sourceFile.statements) {
    if (!isExportedVariableStatement(statement)) continue;
    for (const declaration of statement.declarationList.declarations) {
      if (ts.isIdentifier(declaration.name) && declaration.initializer) {
        declarations.push({ name: declaration.name.text, initializer: declaration.initializer });
      }
    }
  }

  const baseBindings = collectFileDocsBindings(
    sourceFile,
    'utils/docsLinks.ts',
    exportedDocsConstants,
  );
  for (let pass = 0; pass < declarations.length; pass += 1) {
    let progressed = false;
    for (const { name, initializer } of declarations) {
      if (exportedDocsConstants.has(name) || name === 'SHIPPED_DOCS_ROOT') continue;
      const target = resolveDocTargetExpression(
        initializer,
        baseBindings,
        exportedDocsConstants,
        exportedDocsConstants,
      );
      if (target && target.kind === 'doc') {
        exportedDocsConstants.set(name, target);
        baseBindings.constTargets.set(name, target);
        progressed = true;
      }
    }
    if (!progressed) break;
  }

  return exportedDocsConstants;
}

function extractCandidateHttpUrls(text) {
  const urls = [];
  const pattern = /https?:\/\/[^\s"'`<>()[\]{}]+/gi;
  for (const match of text.matchAll(pattern)) {
    urls.push(match[0].replace(/[.,;:!?]+$/, ''));
  }
  return urls;
}

function validateUiDocTarget({ fileLabel, line, target, idsByDoc, renderedByDoc, findings }) {
  if (target.invalidMdFragment) {
    findings.push(
      `${fileLabel}:${line}: ${target.invalidMdFragment} keeps ".md" before "${target.rawFragment}" (append "${target.rawFragment}" outside the helper so ".md" is stripped)`,
    );
    return;
  }

  if (!target.docKey || !idsByDoc.has(target.docKey)) {
    findings.push(
      `${fileLabel}:${line}: broken UI Help link "${target.display}" (no shipped doc "${target.docKey}.md" under public/docs/)`,
    );
    return;
  }

  const fragment = decodeFragment(target.rawFragment);
  if (fragment.invalid) {
    findings.push(`${fileLabel}:${line}: malformed fragment in UI Help link "${target.display}"`);
  } else if (fragment.present && !idsByDoc.get(target.docKey).has(fragment.id)) {
    findings.push(
      `${fileLabel}:${line}: broken UI Help anchor "${target.display}" (no heading id "${fragment.id}" in ${renderedByDoc.get(target.docKey).relative})`,
    );
  }
}

function auditUiSourceHelpLinks({ srcDir, idsByDoc, renderedByDoc, findings }) {
  const uiFiles = collectUiSourceFiles(srcDir);
  if (uiFiles.length === 0) return 0;

  const exportedDocsConstants = loadDocsLinksExports(srcDir);
  let uiLinkCount = 0;

  for (const relative of uiFiles) {
    const fullPath = path.join(srcDir, ...relative.split('/'));
    const source = fs.readFileSync(fullPath, 'utf8');
    if (!UI_SOURCE_PREFILTER.test(source)) continue;

    const fileLabel = `src/${relative}`;
    const sourceFile = ts.createSourceFile(
      fullPath,
      source,
      ts.ScriptTarget.Latest,
      true,
      relative.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
    );
    const bindings = collectFileDocsBindings(sourceFile, relative, exportedDocsConstants);
    const localConsts = new Map();
    const handledNodes = new Set();

    const collectLocalConsts = (node) => {
      if (
        ts.isVariableDeclaration(node) &&
        ts.isIdentifier(node.name) &&
        node.initializer &&
        ts.isVariableDeclarationList(node.parent) &&
        Boolean(node.parent.flags & ts.NodeFlags.Const)
      ) {
        const resolved = resolveDocTargetExpression(
          node.initializer,
          bindings,
          exportedDocsConstants,
          localConsts,
        );
        if (resolved && resolved.kind === 'doc') {
          localConsts.set(node.name.text, resolved);
        }
      }
      ts.forEachChild(node, collectLocalConsts);
    };
    collectLocalConsts(sourceFile);

    const checkForbiddenUrlsInText = (node, text) => {
      if (!/github\.com/i.test(text)) return;
      for (const candidate of extractCandidateHttpUrls(text)) {
        if (isForbiddenGithubTreeUrl(candidate)) {
          const pos = sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile));
          findings.push(
            `${fileLabel}:${pos.line + 1}: forbidden GitHub tree link "${candidate}" (link the shipped Help path instead)`,
          );
        }
      }
    };

    const visit = (node) => {
      if (handledNodes.has(node)) return;

      if (
        ts.isStringLiteral(node) ||
        ts.isNoSubstitutionTemplateLiteral(node) ||
        ts.isTemplateHead(node) ||
        ts.isTemplateMiddle(node) ||
        ts.isTemplateTail(node)
      ) {
        checkForbiddenUrlsInText(node, node.text);
      }

      if (ts.isTemplateExpression(node) || ts.isBinaryExpression(node)) {
        const target = resolveDocTargetExpression(
          node,
          bindings,
          exportedDocsConstants,
          localConsts,
        );
        if (target && target.kind === 'doc') {
          uiLinkCount += 1;
          const pos = sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile));
          validateUiDocTarget({
            fileLabel,
            line: pos.line + 1,
            target,
            idsByDoc,
            renderedByDoc,
            findings,
          });
          if (ts.isTemplateExpression(node)) {
            handledNodes.add(unwrapExpression(node.templateSpans[0].expression));
          } else {
            handledNodes.add(unwrapExpression(node.left));
            handledNodes.add(unwrapExpression(node.right));
          }
          return;
        }
      }

      if (ts.isCallExpression(node)) {
        const calleeName = getDocHelperCallName(node, bindings);
        if (calleeName && node.arguments.length > 0) {
          const argExpr = unwrapExpression(node.arguments[0]);
          const rawArg = getStaticStringValue(argExpr);
          if (rawArg !== null) {
            const target = parseHelperArgTarget(rawArg, calleeName);
            if (target) {
              uiLinkCount += 1;
              const pos = sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile));
              validateUiDocTarget({
                fileLabel,
                line: pos.line + 1,
                target,
                idsByDoc,
                renderedByDoc,
                findings,
              });
              if (argExpr) handledNodes.add(argExpr);
              return;
            }
          }
        }
      }

      if (
        (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) &&
        !ts.isImportDeclaration(node.parent) &&
        !ts.isExportDeclaration(node.parent)
      ) {
        const target = parseDirectDocsLiteral(node.text);
        if (target) {
          uiLinkCount += 1;
          const pos = sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile));
          validateUiDocTarget({
            fileLabel,
            line: pos.line + 1,
            target,
            idsByDoc,
            renderedByDoc,
            findings,
          });
          return;
        }
      }

      ts.forEachChild(node, visit);
    };

    visit(sourceFile);
  }

  return uiLinkCount;
}

export function auditShippedDocsLinks(docsDir = DEFAULT_DOCS_DIR, options = {}) {
  const markdownFiles = collectMarkdownFiles(docsDir);
  if (markdownFiles.length === 0) {
    return {
      docCount: 0,
      internalLinkCount: 0,
      uiLinkCount: 0,
      findings: [`No shipped Markdown files found under ${docsDir}.`],
    };
  }

  const renderedByDoc = new Map();
  const idsByDoc = new Map();

  for (const relative of markdownFiles) {
    const docKey = normalizeDocPath(relative);
    const markdown = fs.readFileSync(path.join(docsDir, ...relative.split('/')), 'utf8');
    const html = marked.parse(markdown, { gfm: true, breaks: false, async: false });
    renderedByDoc.set(docKey, { relative, html });
    idsByDoc.set(docKey, extractDocumentIds(html));
  }

  const findings = [];
  let internalLinkCount = 0;

  for (const [docKey, { relative, html }] of renderedByDoc.entries()) {
    const { anchors, images } = extractLinksAndImages(html);

    for (const rawHref of anchors) {
      const href = rawHref.trim();
      if (!href) continue;

      if (isForbiddenGithubTreeUrl(href)) {
        findings.push(
          `${relative}: forbidden GitHub tree link "${href}" (link the shipped Help path instead)`,
        );
        continue;
      }

      if (/^(?:https?:|mailto:)/i.test(href)) {
        continue;
      }

      if (href.startsWith('#')) {
        internalLinkCount += 1;
        const fragment = decodeFragment(href);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment link "${href}"`);
        } else if (fragment.present && !idsByDoc.get(docKey).has(fragment.id)) {
          findings.push(
            `${relative}: broken intra-document anchor "${href}" (no heading id "${fragment.id}")`,
          );
        }
        continue;
      }

      if (href.startsWith('/docs/')) {
        internalLinkCount += 1;
        const [pathPart, rawFragment = ''] = splitFragment(href);
        const targetDoc = normalizeDocPath(pathPart);
        if (!idsByDoc.has(targetDoc)) {
          findings.push(
            `${relative}: broken in-app Help link "${href}" (no shipped doc "${targetDoc}.md")`,
          );
          continue;
        }
        const fragment = decodeFragment(rawFragment);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment in "${href}"`);
        } else if (fragment.present && !idsByDoc.get(targetDoc).has(fragment.id)) {
          findings.push(
            `${relative}: broken anchor "${href}" (no heading id "${fragment.id}" in ${renderedByDoc.get(targetDoc).relative})`,
          );
        }
        continue;
      }

      const resolved = resolveDocLink(relative, href);
      if (resolved) {
        internalLinkCount += 1;
        if (!idsByDoc.has(resolved.docKey)) {
          findings.push(
            `${relative}: broken shipped Help link "${href}" (resolved to "${resolved.docKey}.md", which is not shipped under public/docs/)`,
          );
          continue;
        }
        const fragment = decodeFragment(resolved.fragment);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment in "${href}"`);
        } else if (fragment.present && !idsByDoc.get(resolved.docKey).has(fragment.id)) {
          findings.push(
            `${relative}: broken anchor "${href}" (no heading id "${fragment.id}" in ${renderedByDoc.get(resolved.docKey).relative})`,
          );
        }
        continue;
      }

      const baselineKey = `${relative} -> ${href}`;
      if (PREEXISTING_REPO_RELATIVE_LINKS.has(baselineKey)) {
        continue;
      }

      findings.push(
        `${relative}: non-shipped relative link "${href}" breaks inside the in-app Help viewer (use inline code for repo paths or link a shipped Help guide)`,
      );
    }

    for (const rawSrc of images) {
      const src = rawSrc.trim();
      if (!src || /^(?:https?:|data:)/i.test(src)) continue;
      findings.push(
        `${relative}: relative image "${src}" is not mirrored under public/docs/ and breaks inside in-app Help`,
      );
    }
  }

  const defaultSrcDir = path.resolve(docsDir, '..', '..', 'src');
  const srcDir =
    options.srcDir !== undefined
      ? options.srcDir
      : fs.existsSync(defaultSrcDir)
        ? defaultSrcDir
        : null;
  const uiLinkCount = srcDir
    ? auditUiSourceHelpLinks({ srcDir, idsByDoc, renderedByDoc, findings })
    : 0;

  return {
    docCount: markdownFiles.length,
    internalLinkCount,
    uiLinkCount,
    findings,
  };
}

const isMainModule = process.argv[1]
  ? pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url
  : false;

if (isMainModule) {
  const result = auditShippedDocsLinks();
  if (result.findings.length > 0) {
    console.error('Shipped docs links audit failed:\n');
    for (const finding of result.findings) {
      console.error(`- ${finding}`);
    }
    process.exit(1);
  }
  const uiSummary = result.uiLinkCount > 0 ? `, ${result.uiLinkCount} UI links` : '';
  console.log(
    `Shipped docs links audit passed (${result.docCount} docs, ${result.internalLinkCount} internal links${uiSummary} checked).`,
  );
}
