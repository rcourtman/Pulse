import js from '@eslint/js';
import tseslint from 'typescript-eslint';
import solid from 'eslint-plugin-solid';
import prettier from 'eslint-config-prettier';
import globals from 'globals';

// Shared helper-centralization rules: prevent reimplementing metric colors,
// time/width formatting, canvas DPR setup, or tooltip state outside canonical
// utilities.
const SHARED_HELPER_CENTRALIZATION_RULES = [
  // Metric color/threshold functions — use @/utils/metricThresholds
  {
    selector:
      'FunctionDeclaration[id.name=/^get(Bar|Usage|Memory|Disk|Cpu|Metric|Threshold)(Color|Colour)/i]',
    message:
      'Use getMetricColor*/getMetricSeverity from @/utils/metricThresholds instead of defining local metric color functions.',
  },
  {
    selector:
      'VariableDeclarator[id.name=/^get(Bar|Usage|Memory|Disk|Cpu|Metric|Threshold)(Color|Colour)/i]',
    message:
      'Use getMetricColor*/getMetricSeverity from @/utils/metricThresholds instead of defining local metric color functions.',
  },
  {
    selector: "VariableDeclarator[id.name='METRIC_THRESHOLDS']",
    message: 'Import METRIC_THRESHOLDS from @/utils/metricThresholds instead of redefining it.',
  },
  // Time formatting — use formatRelativeTime from @/utils/format
  {
    selector: 'FunctionDeclaration[id.name=/^format(RelativeTime|TimeAgo)$/i]',
    message:
      'Use formatRelativeTime from @/utils/format instead of defining local time formatting functions.',
  },
  {
    selector: 'VariableDeclarator[id.name=/^format(RelativeTime|TimeAgo)$/i]',
    message:
      'Use formatRelativeTime from @/utils/format instead of defining local time formatting functions.',
  },
  // formatPowerOnHours — use @/utils/format
  {
    selector: "FunctionDeclaration[id.name='formatPowerOnHours']",
    message: 'Use formatPowerOnHours from @/utils/format instead of defining it locally.',
  },
  {
    selector: "VariableDeclarator[id.name='formatPowerOnHours']",
    message: 'Use formatPowerOnHours from @/utils/format instead of defining it locally.',
  },
  // estimateTextWidth — use @/utils/format
  {
    selector: "FunctionDeclaration[id.name='estimateTextWidth']",
    message: 'Use estimateTextWidth from @/utils/format instead of defining it locally.',
  },
  {
    selector: "VariableDeclarator[id.name='estimateTextWidth']",
    message: 'Use estimateTextWidth from @/utils/format instead of defining it locally.',
  },
  // formatAnomalyRatio / ANOMALY_SEVERITY_CLASS — use @/utils/format
  {
    selector: "FunctionDeclaration[id.name='formatAnomalyRatio']",
    message: 'Use formatAnomalyRatio from @/utils/format instead of defining it locally.',
  },
  {
    selector: "VariableDeclarator[id.name='formatAnomalyRatio']",
    message: 'Use formatAnomalyRatio from @/utils/format instead of defining it locally.',
  },
  {
    selector: "VariableDeclarator[id.name='ANOMALY_SEVERITY_CLASS']",
    message: 'Import ANOMALY_SEVERITY_CLASS from @/utils/format instead of redefining it.',
  },
  // Canvas DPR setup — use setupCanvasDPR from @/utils/canvasRenderQueue
  {
    selector: 'FunctionDeclaration[id.name=/^setupCanvas(For)?DPR$/i]',
    message: 'Use setupCanvasDPR from @/utils/canvasRenderQueue instead of defining it locally.',
  },
  {
    selector: 'VariableDeclarator[id.name=/^setupCanvas(For)?DPR$/i]',
    message: 'Use setupCanvasDPR from @/utils/canvasRenderQueue instead of defining it locally.',
  },
  // Tooltip reimplementation — use useTooltip() from @/hooks/useTooltip
  {
    selector:
      "CallExpression[callee.name='createSignal'] > ArrayExpression > Identifier[name=/^(showTooltip|tooltipVisible|tooltipPos|tooltipPosition)$/]",
    message:
      'Use the useTooltip() hook from @/hooks/useTooltip instead of reimplementing tooltip state.',
  },
];

// Shared CSS/theme safety rules enforced across components, pages, features,
// and presentation helpers.
const SHARED_CSS_SAFETY_RULES = [
  // Full-viewport shells must use semantic background tokens.
  // Hardcoded Tailwind color scales on min-h-screen wrappers are a recurring
  // source of light/dark mismatches on auth/loading screens.
  {
    selector:
      'Literal[value=/(?=.*(?:^|\\s)min-h-screen(?:$|\\s))(?=.*(?:^|\\s)bg-(?:white|black|slate-\\d{2,3}|gray-\\d{2,3}|zinc-\\d{2,3}|neutral-\\d{2,3}|stone-\\d{2,3}|red-\\d{2,3}|orange-\\d{2,3}|amber-\\d{2,3}|yellow-\\d{2,3}|lime-\\d{2,3}|green-\\d{2,3}|emerald-\\d{2,3}|teal-\\d{2,3}|cyan-\\d{2,3}|sky-\\d{2,3}|blue-\\d{2,3}|indigo-\\d{2,3}|violet-\\d{2,3}|purple-\\d{2,3}|fuchsia-\\d{2,3}|pink-\\d{2,3}|rose-\\d{2,3})(?:$|\\s))/]',
    message:
      'Full-screen wrappers (min-h-screen) must use semantic backgrounds (bg-page/bg-surface/bg-surface-alt) instead of hardcoded palette classes.',
  },
  {
    selector:
      'TemplateElement[value.raw=/(?=.*(?:^|\\s)min-h-screen(?:$|\\s))(?=.*(?:^|\\s)bg-(?:white|black|slate-\\d{2,3}|gray-\\d{2,3}|zinc-\\d{2,3}|neutral-\\d{2,3}|stone-\\d{2,3}|red-\\d{2,3}|orange-\\d{2,3}|amber-\\d{2,3}|yellow-\\d{2,3}|lime-\\d{2,3}|green-\\d{2,3}|emerald-\\d{2,3}|teal-\\d{2,3}|cyan-\\d{2,3}|sky-\\d{2,3}|blue-\\d{2,3}|indigo-\\d{2,3}|violet-\\d{2,3}|purple-\\d{2,3}|fuchsia-\\d{2,3}|pink-\\d{2,3}|rose-\\d{2,3})(?:$|\\s))/]',
    message:
      'Full-screen wrappers (min-h-screen) must use semantic backgrounds (bg-page/bg-surface/bg-surface-alt) instead of hardcoded palette classes.',
  },
  // Catch orphaned CSS prefixes (e.g. "hover: " with no utility after it).
  // These produce no CSS output and are always a bug from bad find-replace.
  {
    selector:
      'Literal[value=/(?:^|\\s)(?:hover|focus|active|dark|group-hover|peer-focus|before|after|lg|md|sm|xl|2xl):\\s/]',
    message:
      "Orphaned CSS prefix detected (e.g. 'hover: ' with nothing after it). This is a broken class string — the utility class is missing.",
  },
  {
    selector:
      'TemplateElement[value.raw=/(?:^|\\s)(?:hover|focus|active|dark|group-hover|peer-focus|before|after|lg|md|sm|xl|2xl):\\s/]',
    message:
      "Orphaned CSS prefix detected (e.g. 'hover: ' with nothing after it). This is a broken class string — the utility class is missing.",
  },
  // Block dark-mode white backgrounds, which are almost always unreadable.
  {
    selector: 'Literal[value=/(?:^|\\s)dark:(?:hover:)?bg-white(?:$|\\s)/]',
    message:
      'Avoid dark:bg-white / dark:hover:bg-white. Use semantic surface tokens for dark mode-safe contrast.',
  },
  {
    selector: 'TemplateElement[value.raw=/(?:^|\\s)dark:(?:hover:)?bg-white(?:$|\\s)/]',
    message:
      'Avoid dark:bg-white / dark:hover:bg-white. Use semantic surface tokens for dark mode-safe contrast.',
  },
  // Prevent low-contrast combinations that caused prior regressions.
  {
    selector:
      'Literal[value=/(?=.*(?:^|\\s)bg-(?:base|page)(?:$|\\s))(?=.*(?:^|\\s)text-white(?:$|\\s))/]',
    message:
      'Avoid combining bg-page with text-white. Use semantic pairs like bg-surface + text-base-content or a dedicated accent background.',
  },
  {
    selector:
      'TemplateElement[value.raw=/(?=.*(?:^|\\s)bg-(?:base|page)(?:$|\\s))(?=.*(?:^|\\s)text-white(?:$|\\s))/]',
    message:
      'Avoid combining bg-page with text-white. Use semantic pairs like bg-surface + text-base-content or a dedicated accent background.',
  },
];

// Block hardcoded legacy colors in favor of semantic design system.
// Only flags shades (50-200, 700-800) that look wrong in the opposite
// color mode. Mid-range grays (300-600) are mode-neutral. 900/950 are
// reserved for intentional terminal/code UIs.
// dark:/hover:/focus: variants are excluded by the (?:^|\s) anchor.
const HARDCODED_LEGACY_GRAY_RULES = [
  {
    selector:
      'Literal[value=/(?:^|\\s)(?:bg|text|border|ring)-(?:slate|gray|zinc|neutral)-(?:50|100|200|700|800)(?:$|\\s)/]',
    message:
      'Use semantic design system classes (e.g. bg-surface, text-base-content, border-border) instead of hardcoded tailwind grays. See DESIGN_SYSTEM.md for the token reference.',
  },
  {
    selector:
      'TemplateElement[value.raw=/(?:^|\\s)(?:bg|text|border|ring)-(?:slate|gray|zinc|neutral)-(?:50|100|200|700|800)(?:$|\\s)/]',
    message:
      'Use semantic design system classes (e.g. bg-surface, text-base-content, border-border) instead of hardcoded tailwind grays. See DESIGN_SYSTEM.md for the token reference.',
  },
];

// Block dark-mode contrast regressions caught in pixel audits:
// 1. Opaque bright dark:bg-<hue>-400/500 paired with pastel dark:text-<hue>-200/300/400
//    (WCAG contrast < 3:1; translucent fills like dark:bg-blue-500/20 stay allowed).
// 2. Light-mode hover fills (white or 50/100 grays) without a dark:hover:bg-* pair
//    (flashes white on hover in dark mode; translucent fills like hover:bg-white/10 stay allowed).
const DARK_MODE_CONTRAST_RULES = [
  {
    selector:
      'Literal[value=/(?=.*(?:^|\\s)dark:bg-(?:blue|indigo|sky|cyan|teal|emerald|green|amber|orange|red|purple|violet|pink|rose)-[45]00(?:$|\\s))(?=.*(?:^|\\s)dark:text-(?:blue|indigo|sky|cyan|teal|emerald|green|amber|orange|red|purple|violet|pink|rose)-[234]00(?:$|\\s))/]',
    message:
      'Low-contrast dark-mode combination: opaque dark:bg-*-400/500 with pastel dark:text-*-200/300/400 fails WCAG contrast. Use a tinted dark:bg-*-900/30 (or 950/50) surface or high-contrast dark:text-white / dark:text-slate-950.',
  },
  {
    selector:
      'TemplateElement[value.raw=/(?=.*(?:^|\\s)dark:bg-(?:blue|indigo|sky|cyan|teal|emerald|green|amber|orange|red|purple|violet|pink|rose)-[45]00(?:$|\\s))(?=.*(?:^|\\s)dark:text-(?:blue|indigo|sky|cyan|teal|emerald|green|amber|orange|red|purple|violet|pink|rose)-[234]00(?:$|\\s))/]',
    message:
      'Low-contrast dark-mode combination: opaque dark:bg-*-400/500 with pastel dark:text-*-200/300/400 fails WCAG contrast. Use a tinted dark:bg-*-900/30 (or 950/50) surface or high-contrast dark:text-white / dark:text-slate-950.',
  },
  {
    selector:
      'Literal[value=/^(?!.*(?:^|\\s)dark:hover:bg-).*(?:^|\\s)hover:bg-(?:white|slate-50|slate-100|gray-50|gray-100|zinc-50|zinc-100|neutral-50|neutral-100)(?:$|\\s)/]',
    message:
      'Light hover background without dark:hover:bg-* flashes bright in dark mode. Pair it with dark:hover:bg-* or use hover:bg-surface-hover.',
  },
  {
    selector:
      'TemplateLiteral[expressions.length=0] > TemplateElement[value.raw=/^(?!.*(?:^|\\s)dark:hover:bg-).*(?:^|\\s)hover:bg-(?:white|slate-50|slate-100|gray-50|gray-100|zinc-50|zinc-100|neutral-50|neutral-100)(?:$|\\s)/]',
    message:
      'Light hover background without dark:hover:bg-* flashes bright in dark mode. Pair it with dark:hover:bg-* or use hover:bg-surface-hover.',
  },
];

// Pre-existing component violations tracked by active fixes/PRs; remove each
// entry as its fix lands so the ratchet tightens to zero.
const DARK_MODE_CONTRAST_PREEXISTING_COMPONENT_FILES = [
  'src/components/Settings/APITokenManager.tsx',
];

// Pulse uses Tailwind CSS v4 with its own semantic tokens (bg-page, bg-surface,
// bg-surface-alt, border-border, border-border-subtle, text-base-content,
// text-muted) and does not install DaisyUI. Tailwind v4 silently emits zero CSS
// for unknown DaisyUI classes or the removed `bg-base` utility, breaking
// borders, error/warning colors, toggles, inputs, and keyboard focus rings.
const DEAD_BG_BASE_TOKEN = /^(?:[a-z0-9-]+:)*bg-base(?:\/[0-9]+)?$/;
const UNDEFINED_DAISYUI_TOKEN =
  /^(?:[a-z0-9-]+:)*(?:(?:bg|text|border|divide|ring|outline|fill|stroke)-base-(?:100|200|300)|(?:bg|text|border|divide|ring|outline|fill|stroke)-(?:warning|error|success|info|primary|secondary|accent|neutral)(?:-content)?|(?:input|select|textarea)-(?:bordered|ghost|primary|secondary|accent|info|success|warning|error|xs|sm|md|lg)|(?:toggle|checkbox)-(?:primary|secondary|accent|info|success|warning|error|xs|sm|md|lg)|btn-(?:primary|secondary|accent|info|success|warning|error|ghost|link|outline|active|disabled|xs|sm|md|lg|wide|block|circle|square)|badge-(?:neutral|primary|secondary|accent|ghost|info|success|warning|error|outline|xs|sm|md|lg)|alert-(?:info|success|warning|error)|loading-(?:spinner|dots|ring|ball|bars|infinity|xs|sm|md|lg))(?:\/[0-9]+)?$/;
// Tailwind CSS v4 removed legacy color opacity modifiers (*-opacity-* -> /50
// slash syntax) and has no *-DEFAULT utilities. They silently emit zero CSS in
// v4 (backdrop-opacity-* remains a valid backdrop-filter utility and stays
// allowed).
const DEAD_TAILWIND_V3_TOKEN =
  /^(?:[a-z0-9-]+:)*(?:(?:bg|text|border|ring|divide|placeholder)-opacity-[0-9]+|(?:shadow|drop-shadow|blur|rounded|ring)-DEFAULT)$/;
// In Tailwind CSS v4, outline-none emits outline-style: none, which erases
// keyboard focus outlines in Windows High Contrast / forced-colors mode.
// Tailwind v4 provides outline-hidden for an accessible transparent outline.
const FORCED_COLORS_OUTLINE_NONE_TOKEN = /^(?:[a-z0-9-]+:)*outline-none$/;

function createTokenGuardRule(tokenPattern, formatMessage) {
  return {
    meta: { type: 'problem', schema: [] },
    create(context) {
      function checkText(node, text, skipFirstToken = false, skipLastToken = false) {
        if (!text || !text.trim()) return;
        const tokens = text.split(/\s+/);
        const start = skipFirstToken && !/^\s/.test(text) ? 1 : 0;
        const end = skipLastToken && !/\s$/.test(text) ? tokens.length - 1 : tokens.length;
        for (let index = start; index < end; index += 1) {
          const token = tokens[index];
          if (token && tokenPattern.test(token)) {
            context.report({ node, message: formatMessage(token) });
          }
        }
      }

      return {
        Literal(node) {
          if (typeof node.value === 'string') {
            checkText(node, node.value);
          }
        },
        TemplateElement(node) {
          const parent = node.parent;
          const isFirst = parent?.type === 'TemplateLiteral' && parent.quasis[0] === node;
          checkText(node, node.value.raw, !isFirst, !node.tail);
        },
      };
    },
  };
}

function unwrapChainExpression(node) {
  return node?.type === 'ChainExpression' ? node.expression : node;
}

function getMemberPropertyName(memberNode) {
  if (!memberNode || memberNode.type !== 'MemberExpression') return null;
  if (!memberNode.computed && memberNode.property.type === 'Identifier') {
    return memberNode.property.name;
  }
  if (
    memberNode.computed &&
    memberNode.property.type === 'Literal' &&
    typeof memberNode.property.value === 'string'
  ) {
    return memberNode.property.value;
  }
  return null;
}

function getStaticStringLiteral(node) {
  if (!node) return null;
  if (node.type === 'Literal' && typeof node.value === 'string') {
    return node.value;
  }
  if (
    node.type === 'TemplateLiteral' &&
    node.expressions.length === 0 &&
    node.quasis.length === 1
  ) {
    return node.quasis[0].value.cooked ?? node.quasis[0].value.raw;
  }
  return null;
}

function isDocumentReceiver(node) {
  const target = unwrapChainExpression(node);
  if (!target) return false;
  if (target.type === 'Identifier') return target.name === 'document';
  if (target.type === 'MemberExpression') {
    const prop = getMemberPropertyName(target);
    return prop === 'document' || prop === 'ownerDocument' || prop === 'contentDocument';
  }
  return false;
}

function isWindowReceiver(node) {
  const target = unwrapChainExpression(node);
  if (!target) return false;
  return (
    target.type === 'Identifier' &&
    (target.name === 'window' || target.name === 'globalThis' || target.name === 'self')
  );
}

function isFrameWindowReceiver(node) {
  const target = unwrapChainExpression(node);
  if (!target) return false;
  if (isWindowReceiver(target)) return true;
  if (target.type === 'Identifier' && (target.name === 'parent' || target.name === 'top')) {
    return true;
  }
  if (target.type === 'MemberExpression') {
    const prop = getMemberPropertyName(target);
    return (prop === 'parent' || prop === 'top') && isWindowReceiver(target.object);
  }
  return false;
}

function isNavigatorReceiver(node) {
  const target = unwrapChainExpression(node);
  if (!target) return false;
  if (target.type === 'Identifier') return target.name === 'navigator';
  if (target.type === 'MemberExpression') {
    return getMemberPropertyName(target) === 'navigator' && isWindowReceiver(target.object);
  }
  return false;
}

function isLocationTarget(node) {
  const target = unwrapChainExpression(node);
  if (!target) return false;
  if (target.type === 'Identifier') return target.name === 'location';
  if (target.type === 'MemberExpression') {
    return (
      getMemberPropertyName(target) === 'location' &&
      (isFrameWindowReceiver(target.object) || isDocumentReceiver(target.object))
    );
  }
  return false;
}

function getStaticUrlLead(node) {
  const staticValue = getStaticStringLiteral(node);
  if (staticValue !== null) return staticValue;
  if (node?.type === 'TemplateLiteral' && node.quasis.length > 0) {
    return node.quasis[0].value.cooked ?? node.quasis[0].value.raw;
  }
  return null;
}

function getDangerousUrlScheme(node) {
  const raw = getStaticUrlLead(node);
  if (raw === null) return null;
  // Browsers strip ASCII control chars and whitespace before parsing URL schemes.
  const normalized = raw.replace(/[\u0000-\u0020]+/g, '').toLowerCase();
  if (normalized.startsWith('javascript:')) return 'javascript:';
  if (normalized.startsWith('vbscript:')) return 'vbscript:';
  if (normalized.startsWith('data:')) return 'data:';
  return null;
}

function isWildcardTargetOrigin(node) {
  if (!node) return false;
  if (getStaticStringLiteral(node) === '*') return true;
  if (node.type === 'ObjectExpression') {
    for (const prop of node.properties) {
      if (prop.type !== 'Property' || prop.computed) continue;
      const keyName =
        prop.key.type === 'Identifier'
          ? prop.key.name
          : prop.key.type === 'Literal' && typeof prop.key.value === 'string'
            ? prop.key.value
            : null;
      if (keyName === 'targetOrigin' && getStaticStringLiteral(prop.value) === '*') {
        return true;
      }
    }
  }
  return false;
}

const UNSAFE_DOM_PARSER_MIME_TYPES = new Set([
  'text/html',
  'image/svg+xml',
  'application/xhtml+xml',
]);

const UNSAFE_DYNAMIC_ELEMENT_TAGS = new Set([
  'script',
  'iframe',
  'object',
  'embed',
  'applet',
  'base',
]);

const URL_ATTRIBUTE_NAMES = new Set(['href', 'src', 'action', 'formaction', 'data', 'xlink:href']);
const URL_PROPERTY_NAMES = new Set(['href', 'src', 'action', 'formAction']);

// Audited files permitted to assign imperative element.innerHTML directly
// (post-DOMPurify markdown rewriters and internal SVG map layer renderers).
const IMPERATIVE_INNERHTML_ALLOWED_FILES = [
  'src/features/docs/docMarkdown.ts',
  'src/pages/Docs.tsx',
  'src/components/AI/aiChatUtils.ts',
  'src/features/infrastructureMap/infrastructureMapRender.ts',
  'src/features/infrastructureMap/InfrastructureMapSurface.tsx',
];

const pulseCssGuardPlugin = {
  rules: {
    'no-dead-bg-base': createTokenGuardRule(
      DEAD_BG_BASE_TOKEN,
      (token) =>
        `Dead CSS class "${token}" generates no CSS in Tailwind v4. Use bg-page (for wells on a surface card), bg-surface, or bg-surface-alt instead.`,
    ),
    'no-undefined-daisyui-classes': createTokenGuardRule(
      UNDEFINED_DAISYUI_TOKEN,
      (token) =>
        `Undefined DaisyUI class "${token}" generates no CSS in Pulse. Use Pulse semantic tokens (bg-page, bg-surface, bg-surface-alt, border-border, text-base-content, text-muted) or explicit Tailwind palette colors.`,
    ),
    'no-dead-tailwind-v3-classes': createTokenGuardRule(
      DEAD_TAILWIND_V3_TOKEN,
      (token) =>
        `Dead Tailwind v3 class "${token}" generates no CSS in Tailwind v4. Use slash opacity modifiers (e.g. ring-blue-400/50) or explicit Tailwind v4 utilities instead.`,
    ),
    'no-outline-none': createTokenGuardRule(
      FORCED_COLORS_OUTLINE_NONE_TOKEN,
      (token) =>
        `Tailwind v4 "${token}" sets outline-style: none and removes focus rings in forced-colors / Windows High Contrast mode. Use outline-hidden with a visible focus-visible ring or keep the native outline.`,
    ),
    'no-unsafe-dom-html': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          AssignmentExpression(node) {
            const target = unwrapChainExpression(node.left);
            const prop = getMemberPropertyName(target);
            if (prop === 'outerHTML') {
              context.report({
                node,
                message:
                  'Avoid assigning to outerHTML in production UI source; render through Solid JSX or sanitize with DOMPurify.',
              });
              return;
            }
            if (prop === 'srcdoc') {
              context.report({
                node,
                message:
                  'Avoid assigning to srcdoc in production UI source; it injects raw HTML into frames.',
              });
              return;
            }
            if (
              prop &&
              URL_PROPERTY_NAMES.has(prop) &&
              target?.type === 'MemberExpression' &&
              !isLocationTarget(target.object)
            ) {
              const dangerousScheme = getDangerousUrlScheme(node.right);
              if (dangerousScheme) {
                context.report({
                  node,
                  message: `Avoid assigning a ${dangerousScheme} URL to ${prop} in production UI source; dangerous URL schemes can execute script.`,
                });
              }
            }
          },
          CallExpression(node) {
            const callee = unwrapChainExpression(node.callee);
            const prop = getMemberPropertyName(callee);
            if (prop === 'insertAdjacentHTML') {
              context.report({
                node,
                message:
                  'Avoid insertAdjacentHTML() in production UI source; render through Solid JSX or sanitize with DOMPurify.',
              });
              return;
            }
            if (prop === 'setHTMLUnsafe' || prop === 'parseHTMLUnsafe') {
              context.report({
                node,
                message: `Avoid ${prop}() in production UI source; render through Solid JSX or sanitize with DOMPurify.`,
              });
              return;
            }
            if (prop === 'createContextualFragment') {
              context.report({
                node,
                message:
                  'Avoid Range.createContextualFragment() in production UI source; render through Solid JSX or sanitize with DOMPurify.',
              });
              return;
            }
            if (prop === 'parseFromString') {
              const mimeType = getStaticStringLiteral(node.arguments[1]);
              if (
                mimeType === null ||
                UNSAFE_DOM_PARSER_MIME_TYPES.has(mimeType.trim().toLowerCase())
              ) {
                context.report({
                  node,
                  message:
                    'Avoid DOMParser.parseFromString() for HTML/SVG markup in production UI source; render through Solid JSX or sanitize with DOMPurify.',
                });
              }
              return;
            }
            if ((prop === 'write' || prop === 'writeln') && isDocumentReceiver(callee.object)) {
              context.report({
                node,
                message: `Avoid document.${prop}() in production UI source; it injects raw HTML and can overwrite the document.`,
              });
              return;
            }
            if (
              (prop === 'createElement' || prop === 'createElementNS') &&
              isDocumentReceiver(callee.object)
            ) {
              const tagArg = prop === 'createElementNS' ? node.arguments[1] : node.arguments[0];
              const tag = getStaticStringLiteral(tagArg)?.trim().toLowerCase();
              if (tag && UNSAFE_DYNAMIC_ELEMENT_TAGS.has(tag)) {
                context.report({
                  node,
                  message: `Avoid document.${prop}("${tag}") in production UI source; dynamic script, plugin, iframe, and base tags bypass CSP and static HTML audits.`,
                });
              }
              return;
            }
            if (
              (prop === 'setAttribute' && node.arguments.length >= 2) ||
              (prop === 'setAttributeNS' && node.arguments.length >= 3)
            ) {
              const attrNameArg =
                prop === 'setAttributeNS' ? node.arguments[1] : node.arguments[0];
              const attrValueArg =
                prop === 'setAttributeNS' ? node.arguments[2] : node.arguments[1];
              const attrName = getStaticStringLiteral(attrNameArg)?.trim().toLowerCase();
              if (!attrName) return;
              if (attrName === 'srcdoc') {
                context.report({
                  node,
                  message: `Avoid ${prop}("srcdoc", ...) in production UI source; it injects raw HTML into frames.`,
                });
                return;
              }
              if (/^on[a-z]+$/.test(attrName)) {
                context.report({
                  node,
                  message: `Avoid ${prop}("${attrName}", ...) in production UI source; inline event-handler attributes violate nonce CSP and create XSS sinks.`,
                });
                return;
              }
              if (URL_ATTRIBUTE_NAMES.has(attrName)) {
                const dangerousScheme = getDangerousUrlScheme(attrValueArg);
                if (dangerousScheme) {
                  context.report({
                    node,
                    message: `Avoid ${prop}("${attrName}", "${dangerousScheme}...") in production UI source; dangerous URL schemes can execute script.`,
                  });
                }
              }
            }
          },
        };
      },
    },
    'no-imperative-innerhtml': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          AssignmentExpression(node) {
            const target = unwrapChainExpression(node.left);
            if (getMemberPropertyName(target) === 'innerHTML') {
              context.report({
                node,
                message:
                  'Avoid assigning to innerHTML imperatively in production UI source; render through Solid JSX or use a centralized DOMPurify-sanitized renderer.',
              });
            }
          },
        };
      },
    },
    'no-unsafe-browser-apis': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          AssignmentExpression(node) {
            const target = unwrapChainExpression(node.left);
            if (!target || target.type !== 'MemberExpression') {
              if (isLocationTarget(target)) {
                const dangerousScheme = getDangerousUrlScheme(node.right);
                if (dangerousScheme) {
                  context.report({
                    node,
                    message: `Avoid navigating location to a ${dangerousScheme} URL in production UI source.`,
                  });
                }
              }
              return;
            }
            const prop = getMemberPropertyName(target);
            if (prop === 'domain' && isDocumentReceiver(target.object)) {
              context.report({
                node,
                message:
                  'Avoid assigning to document.domain in production UI source; it weakens same-origin isolation and is deprecated.',
              });
              return;
            }
            if (prop === 'href' && isLocationTarget(target.object)) {
              const dangerousScheme = getDangerousUrlScheme(node.right);
              if (dangerousScheme) {
                context.report({
                  node,
                  message: `Avoid navigating location.href to a ${dangerousScheme} URL in production UI source.`,
                });
              }
              return;
            }
            if (isLocationTarget(target)) {
              const dangerousScheme = getDangerousUrlScheme(node.right);
              if (dangerousScheme) {
                context.report({
                  node,
                  message: `Avoid navigating location to a ${dangerousScheme} URL in production UI source.`,
                });
              }
            }
          },
          CallExpression(node) {
            const callee = unwrapChainExpression(node.callee);
            const prop = getMemberPropertyName(callee);
            if (prop === 'postMessage' && isWildcardTargetOrigin(node.arguments[1])) {
              context.report({
                node,
                message:
                  'Avoid postMessage(..., "*") with a wildcard targetOrigin; specify an explicit origin (e.g. window.location.origin) to prevent cross-origin leaks.',
              });
              return;
            }
            if ((prop === 'assign' || prop === 'replace') && isLocationTarget(callee.object)) {
              const dangerousScheme = getDangerousUrlScheme(node.arguments[0]);
              if (dangerousScheme) {
                context.report({
                  node,
                  message: `Avoid location.${prop}() with a ${dangerousScheme} URL in production UI source.`,
                });
              }
              return;
            }
            if (prop === 'open' && isWindowReceiver(callee.object)) {
              const dangerousScheme = getDangerousUrlScheme(node.arguments[0]);
              if (dangerousScheme) {
                context.report({
                  node,
                  message: `Avoid window.open() with a ${dangerousScheme} URL in production UI source.`,
                });
              }
            }
          },
        };
      },
    },
    'no-direct-browser-transport': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          MemberExpression(node) {
            if (getMemberPropertyName(node) === 'cookie' && isDocumentReceiver(node.object)) {
              context.report({
                node,
                message:
                  'Avoid accessing document.cookie directly in production UI source; route org-context and CSRF cookie handling through @/utils/apiClient.',
              });
            }
          },
          CallExpression(node) {
            const callee = unwrapChainExpression(node.callee);
            const prop = getMemberPropertyName(callee);
            if (prop === 'fetch' && isWindowReceiver(callee.object)) {
              context.report({
                node,
                message:
                  'Use apiFetch or apiFetchJSON from @/utils/apiClient instead of window/globalThis/self.fetch so org scoping, auth, CSRF, and retry stay in one place.',
              });
              return;
            }
            if (prop === 'sendBeacon' && isNavigatorReceiver(callee.object)) {
              context.report({
                node,
                message:
                  'Avoid navigator.sendBeacon() in production UI source; route requests through @/utils/apiClient so org scoping, auth, and CSRF stay enforced.',
              });
            }
          },
          NewExpression(node) {
            const callee = unwrapChainExpression(node.callee);
            const isDirectXhr = callee?.type === 'Identifier' && callee.name === 'XMLHttpRequest';
            const isGlobalXhr =
              callee?.type === 'MemberExpression' &&
              getMemberPropertyName(callee) === 'XMLHttpRequest' &&
              isWindowReceiver(callee.object);
            if (isDirectXhr || isGlobalXhr) {
              context.report({
                node,
                message:
                  'Avoid XMLHttpRequest in production UI source; use apiFetch or apiFetchJSON from @/utils/apiClient so org scoping, auth, CSRF, and retry stay in one place.',
              });
            }
          },
        };
      },
    },
    'no-unsafe-window-open': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          CallExpression(node) {
            const callee = unwrapChainExpression(node.callee);
            if (getMemberPropertyName(callee) !== 'open' || !isWindowReceiver(callee.object)) {
              return;
            }
            if (node.arguments.length === 0) return;
            if (node.arguments.length === 1) {
              context.report({
                node,
                message:
                  'window.open(url) defaults target to "_blank" without noopener; pass "_blank" and "noopener,noreferrer" (or an explicit same-tab target) to prevent reverse tabnabbing.',
              });
              return;
            }
            const targetArg = node.arguments[1];
            const isUndefinedTarget =
              targetArg?.type === 'Identifier' && targetArg.name === 'undefined';
            const target = getStaticStringLiteral(targetArg);
            const normalizedTarget = target?.trim().toLowerCase();
            if (!isUndefinedTarget && normalizedTarget !== '_blank' && normalizedTarget !== '') {
              return;
            }
            if (node.arguments.length < 3) {
              context.report({
                node,
                message:
                  'window.open(..., "_blank") must pass a features string containing "noopener" (e.g. "noopener,noreferrer") to prevent reverse tabnabbing.',
              });
              return;
            }
            const features = getStaticStringLiteral(node.arguments[2]);
            if (features !== null && !/\bnoopener\b/i.test(features)) {
              context.report({
                node,
                message:
                  'window.open(..., "_blank") must pass a features string containing "noopener" (e.g. "noopener,noreferrer") to prevent reverse tabnabbing.',
              });
            }
          },
        };
      },
    },
  },
};

// Pre-existing files using Tailwind v4 outline-none; remove each entry as its
// browser-verified accessibility fix lands so the ratchet tightens to zero.
const OUTLINE_NONE_PREEXISTING_FILES = [
  'src/components/Workloads/GuestDrawerHistory.tsx',
  'src/features/infrastructureMap/InfrastructureMapDrawer.tsx',
  'src/features/infrastructureMap/InfrastructureMapSurface.tsx',
  'src/features/infrastructureMap/infrastructureMapRender.ts',
];

const PRODUCTION_UI_SOURCE_FILES = [
  'src/*.{ts,tsx}',
  'src/components/**/*.{ts,tsx}',
  'src/pages/**/*.{ts,tsx}',
  'src/features/**/*.{ts,tsx}',
  'src/utils/**/*.{ts,tsx}',
  'src/hooks/**/*.{ts,tsx}',
  'src/stores/**/*.{ts,tsx}',
  'src/contexts/**/*.{ts,tsx}',
  'src/routing/**/*.{ts,tsx}',
];

const PRODUCTION_SOURCE_FILES = [...PRODUCTION_UI_SOURCE_FILES, 'src/api/**/*.{ts,tsx}'];

const API_STATUS_RULES = [
  {
    selector:
      "CallExpression[callee.type='MemberExpression'][callee.property.name='includes'][arguments.0.value=/^40[24]$/]",
    message:
      "Do not infer 402/404 from error text. Use isAPIErrorStatus(error, status) from '@/api/responseUtils'.",
  },
  {
    selector:
      "BinaryExpression[operator=/^[!=]==$/][left.type='MemberExpression'][left.object.name='response'][left.property.name='status'][right.raw=/^(204|404|503)$/]",
    message:
      "Do not branch on response.status 204/404/503. Use isAPIResponseStatus(response, status) from '@/api/responseUtils'.",
  },
  {
    selector:
      "BinaryExpression[operator=/^[!=]==$/][right.type='MemberExpression'][right.object.name='response'][right.property.name='status'][left.raw=/^(204|404|503)$/]",
    message:
      "Do not branch on response.status 204/404/503. Use isAPIResponseStatus(response, status) from '@/api/responseUtils'.",
  },
];

const API_PARSING_RULES = [
  {
    selector:
      "CallExpression[callee.type='MemberExpression'][callee.property.name='json'][arguments.length=0]",
    message:
      "Parse through parseRequiredAPIResponse / parseOptionalAPIResponse / parseRequiredJSON from '@/api/responseUtils', not response.json().",
  },
  {
    selector:
      "CallExpression[callee.type='MemberExpression'][callee.object.name='JSON'][callee.property.name='parse']",
    message:
      'Parse through the shared responseUtils parsers (or consumeJSONEventStream for SSE), not JSON.parse().',
  },
];

const API_COLLECTION_RULES = [
  {
    selector:
      "LogicalExpression[operator=/^(\\|\\||\\?\\?)$/][right.type='ArrayExpression'][right.elements.length=0]",
    message:
      "Do not fall back to [] in a governed API module; it invents absence. Use the shared collection normalizers in '@/api/responseUtils' or fail on an unreadable payload.",
  },
  {
    selector:
      "ConditionalExpression[test.type='CallExpression'][test.callee.object.name='Array'][test.callee.property.name='isArray'][alternate.type='ArrayExpression'][alternate.elements.length=0]",
    message:
      "Do not normalize with Array.isArray(x) ? x : []. Use the shared collection normalizers in '@/api/responseUtils'.",
  },
];

// Pre-existing API modules that still call raw response.json(); remove each
// entry once migrated to responseUtils so the ratchet tightens to zero.
const API_RAW_PARSING_PREEXISTING_FILES = ['src/api/onboarding.ts'];

// Pre-existing API modules that still fall back to [] on missing collection
// fields; remove each entry once migrated to responseUtils collection helpers
// so the ratchet tightens to zero.
const API_COLLECTION_FALLBACK_PREEXISTING_FILES = [
  'src/api/agentCapabilities.ts',
  'src/api/agentDiagnostics.ts',
  'src/api/availabilityTargets.ts',
  'src/api/connections.ts',
  'src/api/license.ts',
  'src/api/monitoredSystemLedger.ts',
  'src/api/onboarding.ts',
  'src/api/runtimeInventorySources.ts',
  'src/api/truenas.ts',
  'src/api/vmware.ts',
];

// Pre-existing files containing undefined DaisyUI classes; remove each entry as
// its visual fix lands (with browser verification) so the ratchet tightens to zero.
const UNDEFINED_DAISYUI_PREEXISTING_FILES = [
  'src/components/Infrastructure/AvailabilityProbeStatusCard.tsx',
  'src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityPushConfigSection.tsx',
  'src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityTargetSlot.tsx',
  'src/components/Settings/ProLicensePlanSection.tsx',
  'src/components/Settings/ReportScheduleEditor.tsx',
  'src/components/Settings/ReportingPanel.tsx',
  'src/components/Settings/SelfHostedCommercialRecoverySection.tsx',
  'src/components/Settings/UpdateHistorySection.tsx',
];

const FEATURE_UI_SAFETY_RULES = [
  ...SHARED_HELPER_CENTRALIZATION_RULES,
  ...SHARED_CSS_SAFETY_RULES,
  ...DARK_MODE_CONTRAST_RULES,
];

export default tseslint.config(
  { ignores: ['dist', 'public', 'node_modules', 'src/api/generated'] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ['**/*.{ts,tsx}'],
    languageOptions: {
      globals: { ...globals.browser, ...globals.node },
      parserOptions: {
        sourceType: 'module',
      },
    },
    plugins: {
      solid,
    },
    rules: {
      ...solid.configs.typescript.rules,
      '@typescript-eslint/no-unused-vars': [
        'warn',
        {
          argsIgnorePattern: '^_',
          varsIgnorePattern: '^_',
          caughtErrorsIgnorePattern: '^_',
        },
      ],
      '@typescript-eslint/no-unused-expressions': 'off',
      '@typescript-eslint/no-explicit-any': 'off',
      'no-case-declarations': 'off',
      'no-useless-escape': 'off',
      'prefer-const': 'off',
      'solid/reactivity': 'off',
      'solid/prefer-for': 'off',
      'solid/style-prop': 'off',
      'solid/components-return-once': 'off',
      'solid/self-closing-comp': 'off',
    },
  },
  // Prevent metric threshold/color duplication and unsafe CSS tokens in
  // components and pages.
  {
    files: ['src/components/**/*.{ts,tsx}', 'src/pages/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...SHARED_HELPER_CENTRALIZATION_RULES,
        ...HARDCODED_LEGACY_GRAY_RULES,
        ...SHARED_CSS_SAFETY_RULES,
      ],
    },
  },
  // Enforce dark-mode contrast and hover guards on production components and
  // pages while preserving every rule from the block above.
  {
    files: ['src/components/**/*.{ts,tsx}', 'src/pages/**/*.{ts,tsx}'],
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      ...DARK_MODE_CONTRAST_PREEXISTING_COMPONENT_FILES,
    ],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...SHARED_HELPER_CENTRALIZATION_RULES,
        ...HARDCODED_LEGACY_GRAY_RULES,
        ...SHARED_CSS_SAFETY_RULES,
        ...DARK_MODE_CONTRAST_RULES,
      ],
    },
  },
  // Extend UI safety, dark-mode contrast, and helper-centralization rules to
  // feature surfaces and presentation utilities.
  {
    files: ['src/features/**/*.{ts,tsx}', 'src/utils/**/*.{ts,tsx}'],
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      'src/utils/metricThresholds.ts',
      'src/utils/format.ts',
      'src/utils/canvasRenderQueue.ts',
    ],
    rules: {
      'no-restricted-syntax': ['error', ...FEATURE_UI_SAFETY_RULES],
    },
  },
  // Canonical utility owners still follow CSS and dark-mode contrast rules.
  {
    files: [
      'src/utils/metricThresholds.ts',
      'src/utils/format.ts',
      'src/utils/canvasRenderQueue.ts',
    ],
    rules: {
      'no-restricted-syntax': ['error', ...SHARED_CSS_SAFETY_RULES, ...DARK_MODE_CONTRAST_RULES],
    },
  },
  // Extend CSS safety and dark-mode contrast rules to the top-level app shell,
  // hooks, stores, contexts, and routing helpers so root wrappers and header
  // chrome get the same protections as pages and features.
  {
    files: [
      'src/*.{ts,tsx}',
      'src/hooks/**/*.{ts,tsx}',
      'src/stores/**/*.{ts,tsx}',
      'src/contexts/**/*.{ts,tsx}',
      'src/routing/**/*.{ts,tsx}',
    ],
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}'],
    rules: {
      'no-restricted-syntax': ['error', ...SHARED_CSS_SAFETY_RULES, ...DARK_MODE_CONTRAST_RULES],
    },
  },
  // Block the dead `bg-base` class everywhere in production UI source.
  // Implemented as a dedicated rule so later `no-restricted-syntax` blocks
  // never replace or drop it.
  {
    files: PRODUCTION_UI_SOURCE_FILES,
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}'],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-dead-bg-base': 'error',
    },
  },
  // Block undefined DaisyUI classes across production UI source while tracking
  // pre-existing files until their browser-verified visual fixes land.
  {
    files: PRODUCTION_UI_SOURCE_FILES,
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}', ...UNDEFINED_DAISYUI_PREEXISTING_FILES],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-undefined-daisyui-classes': 'error',
    },
  },
  // Block dead Tailwind v3 utility classes everywhere in production UI source.
  {
    files: PRODUCTION_UI_SOURCE_FILES,
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}'],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-dead-tailwind-v3-classes': 'error',
    },
  },
  // Block Tailwind v4 `outline-none` (outline-style: none) in favor of
  // `outline-hidden` so keyboard focus remains visible in forced-colors mode.
  {
    files: PRODUCTION_UI_SOURCE_FILES,
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}', ...OUTLINE_NONE_PREEXISTING_FILES],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-outline-none': 'error',
    },
  },
  // Block dynamic code evaluation, script URLs, raw DOM HTML injection sinks,
  // and unsafe browser navigation/origin APIs across all production frontend source.
  {
    files: PRODUCTION_SOURCE_FILES,
    ignores: ['**/__tests__/**', '**/*.test.{ts,tsx}', 'src/api/generated/**'],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'no-eval': 'error',
      'no-implied-eval': 'error',
      'no-new-func': 'error',
      'no-script-url': 'error',
      'pulse/no-unsafe-dom-html': 'error',
      'pulse/no-unsafe-browser-apis': 'error',
    },
  },
  // Block imperative element.innerHTML assignments outside explicitly audited
  // DOMPurify markdown post-processors and internal SVG map layer renderers.
  {
    files: PRODUCTION_SOURCE_FILES,
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      'src/api/generated/**',
      ...IMPERATIVE_INNERHTML_ALLOWED_FILES,
    ],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-imperative-innerhtml': 'error',
    },
  },
  // Block window.open(..., "_blank") without "noopener" across production source
  // to prevent reverse tabnabbing.
  {
    files: PRODUCTION_SOURCE_FILES,
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      'src/api/generated/**',
      // Explicit opt-in preserveOpener branch for controlled same-session upgrade flows;
      // default branch passes 'noopener,noreferrer'.
      'src/utils/upgradeNavigation.ts',
    ],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-unsafe-window-open': 'error',
    },
  },
  {
    files: [
      'src/components/Settings/DiagnosticsPanel.tsx',
      'src/components/Settings/ReportingPanel.tsx',
      'src/components/Settings/SystemLogsPanel.tsx',
    ],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@/components/shared/SettingsPanel',
              message:
                'Use @/components/Settings/OperationsPanel so Operations tab headers remain consistent.',
            },
          ],
        },
      ],
    },
  },
  // Production frontend source reaches the API through @/utils/apiClient so
  // org scoping, auth, CSRF, and retry stay in one place.
  {
    files: PRODUCTION_SOURCE_FILES,
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      'src/api/generated/**',
      // Canonical API transport owner.
      'src/utils/apiClient.ts',
      // Docs.tsx fetches static shipped /docs/*.md assets rather than org-scoped API routes.
      'src/pages/Docs.tsx',
    ],
    rules: {
      'no-restricted-globals': [
        'error',
        {
          name: 'fetch',
          message:
            'Use apiFetch or apiFetchJSON from @/utils/apiClient so org scoping, auth and retry stay in one place.',
        },
      ],
    },
  },
  // Block member-call fetch bypasses (window/globalThis/self.fetch),
  // XMLHttpRequest, and navigator.sendBeacon outside the canonical apiClient owner.
  {
    files: PRODUCTION_SOURCE_FILES,
    ignores: [
      '**/__tests__/**',
      '**/*.test.{ts,tsx}',
      'src/api/generated/**',
      // Canonical API transport owner.
      'src/utils/apiClient.ts',
    ],
    plugins: { pulse: pulseCssGuardPlugin },
    rules: {
      'pulse/no-direct-browser-transport': 'error',
    },
  },
  // Presentational Settings sections receive data and actions from their
  // owning state hook instead of calling the API themselves.
  {
    files: [
      'src/components/Settings/DiagnosticsResultsPanel.tsx',
      'src/components/Settings/AgentIntegrationsPanel.tsx',
      'src/components/Settings/AIModelSelectionSection.tsx',
      'src/components/Settings/UpdateHistorySection.tsx',
    ],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@/utils/apiClient',
              message:
                'Presentational Settings sections receive data and actions from their owning state hook; do not call the API client here.',
            },
          ],
        },
      ],
    },
  },
  // API modules read statuses through the responseUtils helpers.
  {
    files: ['src/api/*.ts'],
    ignores: [
      'src/api/responseUtils.ts',
      'src/api/__tests__/**',
      'src/api/**/*.test.ts',
      'src/api/generated/**',
    ],
    rules: {
      'no-restricted-syntax': ['error', ...API_STATUS_RULES],
    },
  },
  // All API modules (except tracked pre-existing files) parse through responseUtils
  // instead of calling raw response.json() or JSON.parse().
  {
    files: ['src/api/*.ts'],
    ignores: [
      'src/api/responseUtils.ts',
      'src/api/__tests__/**',
      'src/api/**/*.test.ts',
      'src/api/generated/**',
      ...API_RAW_PARSING_PREEXISTING_FILES,
    ],
    rules: {
      'no-restricted-syntax': ['error', ...API_STATUS_RULES, ...API_PARSING_RULES],
    },
  },
  // All API modules (except tracked pre-existing files) do not invent empty
  // collections on unreadable payloads (and retain status + parsing guards).
  {
    files: ['src/api/*.ts'],
    ignores: [
      'src/api/responseUtils.ts',
      'src/api/__tests__/**',
      'src/api/**/*.test.ts',
      'src/api/generated/**',
      ...API_RAW_PARSING_PREEXISTING_FILES,
      ...API_COLLECTION_FALLBACK_PREEXISTING_FILES,
    ],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...API_STATUS_RULES,
        ...API_PARSING_RULES,
        ...API_COLLECTION_RULES,
      ],
    },
  },
  // Platform tables use PlatformTableToolbar and createPlatformTableFilterState.
  {
    files: [
      'src/features/docker/**/*.tsx',
      'src/features/kubernetes/**/*.tsx',
      'src/features/truenas/**/*.tsx',
      'src/features/vmware/**/*.tsx',
      'src/features/standalone/**/*.tsx',
      'src/features/proxmox/Proxmox*Table.tsx',
    ],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@/components/shared/SearchInput',
              message:
                'Platform tables take search from PlatformTableToolbar and createPlatformTableFilterState, not a standalone SearchInput.',
            },
            {
              name: '@/components/shared/FilterButtonGroup',
              message:
                'Platform tables take filters from PlatformTableToolbar and createPlatformTableFilterState, not a standalone FilterButtonGroup.',
            },
          ],
        },
      ],
    },
  },
  // No bespoke search signal in a platform inventory table.
  // Compose with FEATURE_UI_SAFETY_RULES so flat-config rule replacement
  // preserves all shared UI safety and dark-mode contrast checks.
  {
    files: [
      'src/features/docker/*Table.tsx',
      'src/features/kubernetes/*Table.tsx',
      'src/features/truenas/*Table.tsx',
      'src/features/vmware/*Table.tsx',
      'src/features/standalone/*Table.tsx',
    ],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...FEATURE_UI_SAFETY_RULES,
        {
          selector:
            "VariableDeclarator[id.type='ArrayPattern'][id.elements.0.name='search'][init.callee.name='createSignal']",
          message:
            'No bespoke search signal in a platform table. Read search from createPlatformTableFilterState.',
        },
      ],
    },
  },
  // Proxmox inline detail drawers render tables through PlatformDetailTable*.
  // Compose with FEATURE_UI_SAFETY_RULES so flat-config rule replacement
  // preserves all shared UI safety and dark-mode contrast checks.
  {
    files: [
      'src/features/proxmox/ProxmoxMailGatewayDrawer.tsx',
      'src/features/proxmox/ProxmoxCephClusterDrawer.tsx',
    ],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@/components/shared/SearchInput',
              message:
                'Platform tables take search from PlatformTableToolbar and createPlatformTableFilterState, not a standalone SearchInput.',
            },
            {
              name: '@/components/shared/FilterButtonGroup',
              message:
                'Platform tables take filters from PlatformTableToolbar and createPlatformTableFilterState, not a standalone FilterButtonGroup.',
            },
            {
              name: '@/components/shared/Table',
              importNames: ['Table', 'TableHeader', 'TableBody'],
              message:
                'Inline detail tables use PlatformDetailTable / PlatformDetailTableHeader / PlatformDetailTableBody from sharedPlatformPage.',
            },
          ],
        },
      ],
      'no-restricted-syntax': [
        'error',
        ...FEATURE_UI_SAFETY_RULES,
        {
          selector: 'JSXOpeningElement[name.name=/^(table|thead|tbody)$/]',
          message:
            'No raw <table>/<thead>/<tbody> in a Proxmox detail drawer. Use PlatformDetailTable* or TechnicalDetailsSection cards.',
        },
      ],
    },
  },
  // TrueNAS Protection keeps search, status and sort out of the URL
  // (storage-recovery forbidden path 9).
  {
    files: ['src/features/truenas/TrueNASProtectionTable.tsx'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@/components/shared/SearchInput',
              message:
                'Platform tables take search from PlatformTableToolbar and createPlatformTableFilterState, not a standalone SearchInput.',
            },
            {
              name: '@/components/shared/FilterButtonGroup',
              message:
                'Platform tables take filters from PlatformTableToolbar and createPlatformTableFilterState, not a standalone FilterButtonGroup.',
            },
            {
              name: '@solidjs/router',
              importNames: ['useSearchParams'],
              message:
                'TrueNAS Protection keeps its filter and sort state out of the URL. Use createPlatformTableFilterState.',
            },
          ],
          patterns: [
            {
              group: ['@/routing/resourceLinks'],
              message: 'TrueNAS Protection must not build recovery links or URL state.',
            },
          ],
        },
      ],
    },
  },
  prettier,
);
