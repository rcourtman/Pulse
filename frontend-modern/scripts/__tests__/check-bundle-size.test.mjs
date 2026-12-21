// @vitest-environment node

import { createHash } from 'node:crypto';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { createCliRunner, warmBuildIntegrityCompileCache } from './cli-test-runner.mjs';

const checker = fileURLToPath(new URL('../check-bundle-size.mjs', import.meta.url));
const frontendRoot = path.resolve(path.dirname(checker), '..');
const runNodeCli = createCliRunner();
// Keep every invocation a fresh process running the real CLI, but do not
// recompile the HTML parser dependency graph for every fixture. Node's cache
// contains bytecode, never module state or validation results. Start it empty
// for this suite and remove it after all children have settled.
const compileCache = mkdtempSync(path.join(os.tmpdir(), 'pulse-bundle-check-bytecode-'));
const childEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
const digest = (content, algorithm = 'sha384') =>
  `${algorithm}-${createHash(algorithm).update(content).digest('base64')}`;
const inventoryError =
  'Error: dist/assets/ is missing, unreadable or irregular. Run "npm run build" from frontend-modern first.\n';
// Each CLI invocation already has a 15-second process deadline. Some cases
// deliberately run it twice; Vitest's five-second default must not expire
// before those bounded invocations can return their integrity verdicts.
const cliCaseTimeout = 35000;

function fixture(algorithm = 'sha384') {
  const root = mkdtempSync(path.join(os.tmpdir(), 'pulse-bundle-check-'));
  mkdirSync(path.join(root, 'scripts'));
  mkdirSync(path.join(root, 'dist/assets'), { recursive: true });
  const script = path.join(root, 'scripts/check-bundle-size.mjs');
  cpSync(checker, script);
  cpSync(path.join(path.dirname(checker), 'build-integrity.mjs'), path.join(root, 'scripts/build-integrity.mjs'));
  // The copied CLI uses the same already-declared, locked parser as the real
  // build check. No dependency install or resource loading occurs in fixtures.
  symlinkSync(
    path.resolve(path.dirname(checker), '../node_modules'),
    path.join(root, 'node_modules'),
    'junction',
  );
  const files = {
    'index-aaaaaaaa.js': 'import "./vendor-bbbbbbbb.js"; import("./lazy-dddddddd.js");\n',
    'vendor-bbbbbbbb.js': 'export { shared } from "./shared-cccccccc.js";\n',
    'shared-cccccccc.js': 'export const shared = true;\n',
    'lazy-dddddddd.js': 'export const lazy = true;\n',
  };
  for (const [name, bytes] of Object.entries(files)) {
    writeFileSync(path.join(root, 'dist/assets', name), bytes);
  }
  const f = {
    root,
    files,
    map: {
      integrity: Object.fromEntries(
        Object.entries(files).map(([name, bytes]) => [`/assets/${name}`, digest(bytes, algorithm)]),
      ),
    },
    entry: digest(files['index-aaaaaaaa.js'], algorithm),
    entryAttribute: 'integrity',
    preloadAttribute: 'integrity',
    entryFile: 'index-aaaaaaaa.js',
    extraMaps: 0,
    commentedMap: false,
    transformHTML: (html) => html,
    preloads: {
      'vendor-bbbbbbbb.js': digest(files['vendor-bbbbbbbb.js'], algorithm),
      'shared-cccccccc.js': digest(files['shared-cccccccc.js'], algorithm),
    },
    baseline: {
      chunks: { index: { baselineGzip: 1000 } },
      totals: { js: { baselineGzip: 10000 }, css: { baselineGzip: 10000 } },
    },
    async run({ stderr = '' } = {}) {
      const mapTag = `<script type="importmap">${JSON.stringify(f.map)}</script>`;
      const html = f.transformHTML(`<!-- Generated build fixture -->\n${f.commentedMap ? `<!--${mapTag}-->` : mapTag}\n${mapTag.repeat(f.extraMaps)}\n<script type="module" src="/assets/${f.entryFile}" ${f.entryAttribute}="${f.entry}"></script>\n${Object.entries(
        f.preloads,
      )
        .map(
          ([file, hash]) =>
            `<link rel="modulepreload" href="/assets/${file}" ${f.preloadAttribute}="${hash}">`,
        )
        .join('\n')}\n`);
      const htmlBytes = Buffer.isBuffer(html) ? html : Buffer.from(html);
      writeFileSync(path.join(root, 'dist/index.html'), htmlBytes);
      const baseline = JSON.stringify(f.baseline);
      writeFileSync(path.join(root, '.bundlesize.json'), baseline);
      const result = await runNodeCli([script], {
        cwd: root,
        env: childEnv,
        timeout: 15000,
      });
      expect(result.error).toBeUndefined();
      expect(result.signal).toBeNull();
      // The checker is read-only even when rejecting a build.
      expect(readFileSync(path.join(root, 'dist/index.html'))).toEqual(htmlBytes);
      expect(readFileSync(path.join(root, '.bundlesize.json'), 'utf8')).toBe(baseline);
      expect(result.stderr).toBe(stderr);
      return result;
    },
  };
  return f;
}

async function withFixture(algorithmOrFn, maybeFn) {
  const algorithm = typeof algorithmOrFn === 'function' ? 'sha384' : algorithmOrFn;
  const fn = typeof algorithmOrFn === 'function' ? algorithmOrFn : maybeFn;
  const f = fixture(algorithm);
  try {
    return await fn(f);
  } finally {
    rmSync(f.root, { recursive: true, force: true });
  }
}

beforeAll(async () => {
  await warmBuildIntegrityCompileCache(frontendRoot, childEnv);
}, cliCaseTimeout);

afterAll(() => {
  rmSync(compileCache, { recursive: true, force: true });
});

describe.concurrent('complete asset budget inventory', { timeout: cliCaseTimeout }, () => {
  // Deterministic incompressible content makes each nested asset alone exceed
  // the unchanged 10 kB fixture total, independently of minifier/clock state.
  const largeAsset = Buffer.concat(
    Array.from({ length: 2048 }, (_, index) =>
      createHash('sha256').update(String(index)).digest(),
    ),
  );

  it.each(['js', 'css'])('counts nested %s in its total budget', async (extension) => {
    await withFixture(async (f) => {
      const name = `nested/deeper/feature-eeeeeeee.${extension}`;
      mkdirSync(path.join(f.root, 'dist/assets/nested/deeper'), { recursive: true });
      writeFileSync(path.join(f.root, 'dist/assets', name), largeAsset);
      if (extension === 'js') f.map.integrity[`/assets/${name}`] = digest(largeAsset);

      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain(`total-${extension}:`);
      expect(result.stdout).toContain('exceeds max');
      expect(result.stdout).toContain('integrity match JS and CSS asset bytes.');
    });
  });

  it('reports an over-budget chunk in exact gzip bytes when kB rounding hides the excess', async () => {
    await withFixture(async (f) => {
      const actual = gzipSync(Buffer.from(f.files['index-aaaaaaaa.js']), { level: 6 }).length;
      // Zero threshold makes max equal the baseline, so the entry is one byte over.
      f.baseline.defaultThresholdPercent = 0;
      f.baseline.chunks.index.baselineGzip = actual - 1;

      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain(
        `  index: ${(actual / 1024).toFixed(2)} kB exceeds max ${((actual - 1) / 1024).toFixed(2)} kB`,
      );
      expect(result.stdout).toContain(`gzip ${actual} B vs max ${actual - 1} B, over by 1 B`);
      expect(result.stdout).not.toContain('over by 0.00 kB');
    });
  });

  it('tracks nested chunks by their relative path, including matching basenames', async () => {
    await withFixture(async (f) => {
      for (const directory of ['first', 'second']) {
        const name = `${directory}/feature-eeeeeeee.js`;
        mkdirSync(path.join(f.root, 'dist/assets', directory));
        const bytes = `export const name = '${directory}';\n`;
        writeFileSync(path.join(f.root, 'dist/assets', name), bytes);
        f.map.integrity[`/assets/${name}`] = digest(bytes);
        f.baseline.chunks[`${directory}/feature`] = { baselineGzip: 1000 };
      }

      const result = await f.run();
      expect(result.status).toBe(0);
      expect(result.stdout).toContain('first/feature');
      expect(result.stdout).toContain('second/feature');
      expect(result.stdout).toContain('All chunks within budget.');
    });
  });

  it('uses the complete inventory when intentionally generating a baseline', async () => {
    await withFixture(async (f) => {
      mkdirSync(path.join(f.root, 'dist/assets/nested/deeper'), { recursive: true });
      for (const extension of ['js', 'css']) {
        const name = `nested/deeper/feature-eeeeeeee.${extension}`;
        writeFileSync(path.join(f.root, 'dist/assets', name), largeAsset);
        if (extension === 'js') f.map.integrity[`/assets/${name}`] = digest(largeAsset);
      }
      expect((await f.run()).status).toBe(1);

      const result = await runNodeCli(
        [path.join(f.root, 'scripts/check-bundle-size.mjs'), '--update-baseline'],
        { cwd: f.root, env: childEnv, timeout: 15000 },
      );
      expect(result.error).toBeUndefined();
      expect(result.signal).toBeNull();
      expect(result.stderr).toBe('');
      expect(result.status).toBe(0);
      const baseline = JSON.parse(readFileSync(path.join(f.root, '.bundlesize.json'), 'utf8'));
      const largeGzip = gzipSync(largeAsset, { level: 6 }).length;
      expect(baseline.chunks['nested/deeper/feature'].baselineGzip).toBe(largeGzip);
      expect(baseline.totals.js.baselineGzip).toBe(
        largeGzip +
          Object.values(f.files).reduce(
            (total, bytes) => total + gzipSync(bytes, { level: 6 }).length,
            0,
          ),
      );
      expect(baseline.totals.css.baselineGzip).toBe(largeGzip);
    });
  });

  it('counts code below a directory whose name ends in .js instead of reading it as a file', async () => {
    await withFixture(async (f) => {
      const directory = path.join(f.root, 'dist/assets/styles.js');
      mkdirSync(directory);
      writeFileSync(path.join(directory, 'feature-eeeeeeee.css'), largeAsset);
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('total-css:');
    });
  });

  it.each(['js', 'css', 'png', 'directory'])(
    'rejects a symlinked %s entry without rewriting the baseline or build',
    async (extension) => {
      await withFixture(async (f) => {
        const target = path.join(f.root, 'outside-assets');
        if (extension === 'directory') mkdirSync(target);
        else writeFileSync(target, largeAsset);
        symlinkSync(target, path.join(f.root, 'dist/assets', `alias.${extension}`));
        const result = await f.run({ stderr: inventoryError });
        expect(result.status).toBe(1);
        expect(result.stdout).not.toContain('All chunks within budget.');
      });
    },
  );
});

describe.concurrent('built JavaScript integrity checks', { timeout: cliCaseTimeout }, () => {
  it.each(['sha256', 'sha384', 'sha512'])(
    'accepts correct %s bytes and transitive static preloads',
    async (algorithm) => {
      await withFixture(algorithm, async (f) => {
        const result = await f.run();
        expect(result.status).toBe(0);
        expect(result.stdout).toContain('All chunks within budget.');
      });
    },
  );

  it.each([
    [
      'stale import-map digest',
      (f) => {
        f.map.integrity['/assets/lazy-dddddddd.js'] = digest('old lazy chunk');
      },
    ],
    [
      'empty import-map digest',
      (f) => {
        f.map.integrity['/assets/lazy-dddddddd.js'] = '';
      },
    ],
    [
      'unsupported import-map digest',
      (f) => {
        f.map.integrity['/assets/lazy-dddddddd.js'] = 'sha1-deadbeef';
      },
    ],
    [
      'empty entry digest',
      (f) => {
        f.entry = '';
      },
    ],
    [
      'empty preload digest',
      (f) => {
        f.preloads['vendor-bbbbbbbb.js'] = '';
      },
    ],
    [
      'malformed digest',
      (f) => {
        f.map.integrity['/assets/lazy-dddddddd.js'] = 'sha384-not-a-digest';
      },
    ],
    [
      'stale entry digest',
      (f) => {
        f.entry = digest('old entry');
      },
    ],
    [
      'stale preload digest',
      (f) => {
        f.preloads['vendor-bbbbbbbb.js'] = digest('old vendor');
      },
    ],
    [
      'changed lazy chunk bytes',
      (f) => {
        writeFileSync(
          path.join(f.root, 'dist/assets/lazy-dddddddd.js'),
          'export const lazy = false;\n',
        );
      },
    ],
    [
      'non-string digest',
      (f) => {
        f.map.integrity['/assets/lazy-dddddddd.js'] = { hash: digest(f.files['lazy-dddddddd.js']) };
      },
    ],
  ])('rejects %s instead of certifying only metadata presence', async (_name, change) => {
    await withFixture(async (f) => {
      change(f);
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toMatch(/(?:integrity.*mismatch|invalid or unsupported integrity)/i);
    });
  });

  it.each(
    [null, [], 'not an object', { integrity: [] }, { integrity: 'not an object' }].map((value) => [
      value,
    ]),
  )('rejects malformed import-map shape %j with a bounded diagnostic', async (map) => {
    await withFixture(async (f) => {
      f.map = map;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toMatch(/importmap.*integrity/i);
    });
  });

  it('does not let a matching weaker digest override a stale stronger digest', async () => {
    await withFixture(async (f) => {
      f.map.integrity['/assets/lazy-dddddddd.js'] =
        `${digest(f.files['lazy-dddddddd.js'], 'sha256')} ${digest('old lazy chunk', 'sha512')}`;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toMatch(/integrity.*mismatch/i);
    });
  });

  it('accepts all-correct metadata with multiple supported algorithms', async () => {
    await withFixture(async (f) => {
      f.map.integrity['/assets/lazy-dddddddd.js'] = ['sha256', 'sha384', 'sha512']
        .map((algorithm) => digest(f.files['lazy-dddddddd.js'], algorithm))
        .join(' \t');
      expect((await f.run()).status).toBe(0);
    });
  });

  it('intentionally rejects conflicting weaker alternatives in generated output', async () => {
    await withFixture(async (f) => {
      f.map.integrity['/assets/lazy-dddddddd.js'] =
        `${digest('old lazy chunk', 'sha256')} ${digest(f.files['lazy-dddddddd.js'], 'sha512')}`;
      expect((await f.run()).status).toBe(1);
    });
  });

  it('compares raw asset bytes rather than decoded text', async () => {
    await withFixture(async (f) => {
      const bytes = Buffer.concat([Buffer.from(f.files['lazy-dddddddd.js']), Buffer.from([0xff])]);
      writeFileSync(path.join(f.root, 'dist/assets/lazy-dddddddd.js'), bytes);
      f.map.integrity['/assets/lazy-dddddddd.js'] = digest(bytes);
      expect((await f.run()).status).toBe(0);
      f.map.integrity['/assets/lazy-dddddddd.js'] = digest(bytes.toString('utf8'));
      expect((await f.run()).status).toBe(1);
    });
  });

  it.each(['entryAttribute', 'preloadAttribute'])(
    'does not mistake data-integrity for %s',
    async (attribute) => {
      await withFixture(async (f) => {
        f[attribute] = 'data-integrity';
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('invalid or unsupported integrity metadata');
      });
    },
  );

  it('rejects duplicate import maps rather than checking only the first', async () => {
    await withFixture(async (f) => {
      f.extraMaps = 1;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('exactly one importmap');
    });
  });

  it('does not treat a commented-out import map as enforced metadata', async () => {
    await withFixture(async (f) => {
      f.commentedMap = true;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('importmap script block missing');
    });
  });

  it.each([
    ['split map tag', '<script type="importmap"', '<scr<!-- gap -->ipt type="importmap"'],
    ['split map attribute', 'type="importmap"', 'ty<!-- gap -->pe="importmap"'],
    ['split map value', 'type="importmap"', 'type="import<!-- gap -->map"'],
    ['comment as tag separator', '<script type="importmap"', '<script<!-- -->type="importmap"'],
    ['comment inside map tag', '<script type="importmap"', '<script <!-- -->type="importmap"'],
    ['split entry tag', '<script type="module"', '<scr<!-- gap -->ipt type="module"'],
    ['split entry source', 'src="/assets/', 'sr<!-- gap -->c="/assets/'],
    ['split entry integrity', 'integrity="sha384-', 'integri<!-- gap -->ty="sha384-'],
    ['comment inside integrity value', 'integrity="sha384-', 'integrity="sha384-<!-- gap -->'],
    [
      'split preload integrity',
      'href="/assets/vendor-bbbbbbbb.js" integrity=',
      'href="/assets/vendor-bbbbbbbb.js" integri<!-- gap -->ty=',
    ],
  ])('rejects %s without reconstructing browser-inactive controls', async (_name, before, after) => {
    await withFixture(async (f) => {
      f.transformHTML = (html) => html.replace(before, after);
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toMatch(/(?:importmap|entry script|integrity)/i);
    });
  });

  it('does not certify controls after an unterminated comment', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        '<!-- unfinished\n' + html.replace('<!-- Generated build fixture -->', '');
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('importmap script block missing');
    });
  });

  it.each([
    ['template', (map) => `<template>${map}</template>`],
    ['attribute', (map) => `<div title='${map}'></div>`],
    [
      'script text',
      (map) => `<script type="application/json">${map.replace('</script>', '<\\/script>')}</script>`,
    ],
    ['textarea', (map) => `<textarea>${map}</textarea>`],
    ['foreign namespace', (map) => `<svg>${map}</svg>`],
  ])('does not treat an import map in %s as document metadata', async (_name, wrap) => {
    await withFixture(async (f) => {
      f.transformHTML = (html) => html.replace(/<script type="importmap">.*?<\/script>/, wrap);
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('importmap script block missing');
    });
  });

  it.each([
    ['unquoted rel', (tag) => tag.replace('rel="modulepreload"', 'rel=modulepreload')],
    ['greater-than attribute', (tag) => tag.replace('<link ', '<link title=">" ')],
    ['short comment', (tag) => `<!-->${tag}<!-- -->`],
    ['short dash comment', (tag) => `<!--->${tag}<!-- -->`],
    ['alternate comment close', (tag) => `<!-- a --!>${tag}-->`],
    ['comment opener in attribute', (tag) => `<meta content="<!--">${tag}<!-- -->`],
    [
      'mixed-case rel tokens',
      (tag) => tag.replace('rel="modulepreload"', 'rel="alternate MODULEPRELOAD"'),
    ],
  ])('still inspects a browser-active lazy preload with %s', async (_name, wrap) => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        html +
        wrap(
          `<link rel="modulepreload" href="/assets/lazy-dddddddd.js" integrity="${f.map.integrity['/assets/lazy-dddddddd.js']}">`,
        );
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('modulepreload of lazy chunk');
    });
  });

  it.each(['body', 'head'])(
    'does not certify controls hidden in %s noscript with scripting enabled',
    async (position) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) =>
          position === 'head'
            ? `<html><head><noscript>${html}</noscript></head><body></body></html>`
            : `<body><noscript>${html}</noscript></body>`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('importmap script block missing');
      });
    },
  );

  it('fails closed if the parser changes to scripting-disabled tokenization', async () => {
    await withFixture(async (f) => {
      const script = path.join(f.root, 'scripts/build-integrity.mjs');
      const source = readFileSync(script, 'utf8');
      const changed = source.replace('scriptingEnabled: true', 'scriptingEnabled: false');
      expect(changed).not.toBe(source);
      writeFileSync(script, changed);
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('HTML parser scripting mode is unsupported');
    });
  });

  it('refuses unsupported declarative shadow controls rather than ignoring them', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) => `<div><template shadowrootmode="open">${html}</template></div>`;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('declarative shadow DOM controls are unverified');
    });
  });

  it('uses the HTML byte encoding rather than pre-decoding every document as UTF-8', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        Buffer.concat([Buffer.from([0xff, 0xfe]), Buffer.from(html, 'utf16le')]);
      expect((await f.run()).status).toBe(0);
    });
  });

  it('accepts real controls with benign comments and the plain Vite noscript fallback', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        html +
        '<!-- <script type="importmap">not a map</script> --><noscript>You need to enable JavaScript to run this app.</noscript>';
      expect((await f.run()).status).toBe(0);
    });
  });

  it('never executes inline scripts while inventorying the built document', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        html +
        '<script nonce="__CSP_NONCE__">document.querySelector(\'script[type="importmap"]\').remove(); console.error("executed");</script>';
      expect((await f.run()).status).toBe(0);
    });
  });

  it('refuses an external import map even when inline JSON contains matching digests', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        html.replace('type="importmap"', 'type="importmap" src="/assets/map.json"');
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('importmap must be inline');
    });
  });

  it('refuses duplicate module entries rather than choosing a convenient match', async () => {
    await withFixture(async (f) => {
      f.transformHTML = (html) =>
        html +
        `<script type="module" src="/assets/lazy-dddddddd.js" integrity="${f.map.integrity['/assets/lazy-dddddddd.js']}"></script>`;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('exactly one external module entry');
    });
  });

  it('rejects an entry outside the built JS inventory even if its bytes and hash match', async () => {
    await withFixture(async (f) => {
      const bytes = 'export const outside = true;\n';
      writeFileSync(path.join(f.root, 'dist/outside.js'), bytes);
      f.entryFile = '../outside.js';
      f.entry = digest(bytes);
      f.preloads = {};
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('missing or invalid JS asset');
    });
  });

  it('still rejects missing import-map coverage', async () => {
    await withFixture(async (f) => {
      delete f.map.integrity['/assets/lazy-dddddddd.js'];
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain(
        'importmap integrity missing entry for /assets/lazy-dddddddd.js',
      );
    });
  });

  it('still rejects a lazy route preload even with a correct digest', async () => {
    await withFixture(async (f) => {
      f.preloads['lazy-dddddddd.js'] = f.map.integrity['/assets/lazy-dddddddd.js'];
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('modulepreload of lazy chunk');
    });
  });

  it('still enforces the unchanged size budget for correct build bytes', async () => {
    await withFixture(async (f) => {
      f.baseline.chunks.index.baselineGzip = 1;
      const result = await f.run();
      expect(result.status).toBe(1);
      expect(result.stdout).toContain('bundle size violation');
      expect(result.stdout).not.toContain('preload posture violation');
    });
  });
});

describe.concurrent(
  'stylesheet, importmap inventory, and external script integrity checks',
  { timeout: cliCaseTimeout },
  () => {
    it.each(['sha256', 'sha384', 'sha512'])(
      'accepts built CSS stylesheets with valid %s integrity alongside unlinked lazy CSS chunks',
      async (algorithm) => {
        await withFixture(algorithm, async (f) => {
          const cssBytes = Buffer.from('body { color: #111827; }\n');
          const lazyCssBytes = Buffer.from('.lazy-route { display: grid; }\n');
          writeFileSync(path.join(f.root, 'dist/assets/index-eeeeeeee.css'), cssBytes);
          writeFileSync(path.join(f.root, 'dist/assets/lazy-ffffffff.css'), lazyCssBytes);
          f.transformHTML = (html) =>
            html +
            `<link rel="stylesheet" crossorigin="" href="/assets/index-eeeeeeee.css" integrity="${digest(cssBytes, algorithm)}">\n`;
          const result = await f.run();
          expect(result.status).toBe(0);
          expect(result.stdout).toContain('integrity match JS and CSS asset bytes.');
        });
      },
    );

    it('accepts nested CSS stylesheets and hashes raw stylesheet bytes', async () => {
      await withFixture(async (f) => {
        const cssBytes = Buffer.concat([Buffer.from('body { color: #000; }\n'), Buffer.from([0xff])]);
        mkdirSync(path.join(f.root, 'dist/assets/nested'), { recursive: true });
        writeFileSync(path.join(f.root, 'dist/assets/nested/theme-eeeeeeee.css'), cssBytes);
        f.transformHTML = (html) =>
          html +
          `<link rel="alternate STYLESHEET" href="/assets/nested/theme-eeeeeeee.css" integrity="${digest(cssBytes)}">\n`;
        expect((await f.run()).status).toBe(0);
        f.transformHTML = (html) =>
          html +
          `<link rel="alternate STYLESHEET" href="/assets/nested/theme-eeeeeeee.css" integrity="${digest(cssBytes.toString('utf8'))}">\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('integrity mismatch against built asset bytes');
      });
    });

    it.each([
      ['missing integrity attribute', () => '<link rel="stylesheet" href="/assets/index-eeeeeeee.css">'],
      [
        'data-integrity spoof',
        (hash) => `<link rel="stylesheet" href="/assets/index-eeeeeeee.css" data-integrity="${hash}">`,
      ],
      ['empty integrity', () => '<link rel="stylesheet" href="/assets/index-eeeeeeee.css" integrity="">'],
      [
        'unsupported sha1 algorithm',
        () => '<link rel="stylesheet" href="/assets/index-eeeeeeee.css" integrity="sha1-deadbeef">',
      ],
      [
        'stale stylesheet digest',
        () =>
          `<link rel="stylesheet" href="/assets/index-eeeeeeee.css" integrity="${digest('stale css')}">`,
      ],
      [
        'mixed-case multi-token rel without integrity',
        () => '<link rel="alternate STYLESHEET" href="/assets/index-eeeeeeee.css">',
      ],
    ])('rejects built stylesheet link with %s', async (_name, makeTag) => {
      await withFixture(async (f) => {
        const cssBytes = 'body { margin: 0; }\n';
        writeFileSync(path.join(f.root, 'dist/assets/index-eeeeeeee.css'), cssBytes);
        f.transformHTML = (html) => `${html}${makeTag(digest(cssBytes))}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toMatch(
          /stylesheet \/assets\/index-eeeeeeee\.css (?:has invalid or unsupported integrity|integrity mismatch)/,
        );
      });
    });

    it.each([
      [
        'missing CSS asset',
        '<link rel="stylesheet" href="/assets/missing-eeeeeeee.css" integrity="sha384-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">',
        /stylesheet link references a missing or invalid CSS asset/,
        'missing-eeeeeeee.css',
      ],
      [
        'path traversal CSS asset',
        '<link rel="stylesheet" href="/assets/../outside-secret.css" integrity="sha384-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">',
        /stylesheet link references a missing or invalid CSS asset/,
        'outside-secret.css',
      ],
      [
        'external CDN stylesheet',
        '<link rel="stylesheet" href="https://cdn.example.invalid/secret-theme.css" integrity="sha384-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">',
        /stylesheet link with unrecognized href/,
        'secret-theme.css',
      ],
      [
        'stylesheet without href',
        '<link rel="stylesheet" integrity="sha384-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">',
        /stylesheet link with unrecognized href/,
        null,
      ],
    ])('rejects %s without echoing untrusted HTML href text', async (_name, tag, pattern, secretText) => {
      await withFixture(async (f) => {
        writeFileSync(path.join(f.root, 'dist/outside-secret.css'), 'body {}\n');
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toMatch(pattern);
        if (secretText) expect(result.stdout).not.toContain(secretText);
      });
    });

    it.each([
      ['stale JS chunk key', '/assets/removed-chunk-eeeeeeee.js', 'removed-chunk-eeeeeeee.js'],
      ['off-origin URL key', 'https://cdn.example.invalid/injected-secret.js', 'injected-secret.js'],
      ['traversal key', '/assets/../outside-secret.js', 'outside-secret.js'],
      ['non-JS CSS key', '/assets/index-eeeeeeee.css', 'index-eeeeeeee.css'],
    ])(
      'rejects phantom importmap integrity entry (%s) without echoing untrusted keys',
      async (_name, key, secretText) => {
        await withFixture(async (f) => {
          writeFileSync(path.join(f.root, 'dist/assets/index-eeeeeeee.css'), 'body {}\n');
          f.map.integrity[key] = digest('phantom');
          const result = await f.run();
          expect(result.status).toBe(1);
          expect(result.stdout).toContain(
            'importmap integrity references a missing or invalid JS asset',
          );
          expect(result.stdout).not.toContain(secretText);
        });
      },
    );

    it.each([
      ['classic asset script', '<script src="/assets/index-aaaaaaaa.js"></script>'],
      [
        'external text/javascript script',
        '<script type="text/javascript" src="https://cdn.example.invalid/analytics.js"></script>',
      ],
    ])('rejects unexpected %s tag in built index.html', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('must not contain non-module external script tags');
        expect(result.stdout).not.toContain('analytics.js');
      });
    });
  },
);

describe.concurrent(
  'CSP, link origin, importmap keys, and dist tree admission checks',
  { timeout: cliCaseTimeout },
  () => {
    it('accepts same-origin root-relative icon links alongside nonced inline bootstrap tags', async () => {
      await withFixture(async (f) => {
        writeFileSync(path.join(f.root, 'dist/logo.svg'), '<svg></svg>\n');
        f.transformHTML = (html) =>
          `<link rel="icon" type="image/svg+xml" href="/logo.svg">\n` +
          `<style nonce="__CSP_NONCE__">html { background: #fff; }</style>\n` +
          `<script nonce="__CSP_NONCE__">window.__themeBoot = true;</script>\n` +
          html;
        const result = await f.run();
        expect(result.status).toBe(0);
        expect(result.stdout).toContain('All chunks within budget.');
      });
    });

    it.each([
      ['imports', { 'solid-js': 'https://cdn.example.invalid/hijack-secret.js' }, 'hijack-secret.js'],
      ['scopes', { '/': { app: '/assets/evil-secret.js' } }, 'evil-secret.js'],
      ['extra', { token: 'leaked-secret' }, 'leaked-secret'],
    ])(
      'rejects importmap containing %s remapping or extra keys without echoing untrusted values',
      async (key, value, secretText) => {
        await withFixture(async (f) => {
          f.map[key] = value;
          const result = await f.run();
          expect(result.status).toBe(1);
          expect(result.stdout).toContain('importmap in index.html must only contain an integrity block');
          expect(result.stdout).not.toContain(secretText);
        });
      },
    );

    it.each([
      ['plain inline module', '<script type="module">import("/assets/lazy-dddddddd.js");</script>'],
      ['whitespace-padded uppercase module', '<script type=" MODULE ">console.log(1);</script>'],
    ])('rejects %s scripts in built index.html', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain inline module script tags');
      });
    });

    it.each([
      ['body onload', '<body onload="alert(\'xss-secret\')"></body>'],
      ['link onerror', '<link rel="icon" href="/logo.svg" onerror="alert(\'xss-secret\')">'],
      ['svg onload', '<svg onload="alert(\'xss-secret\')"></svg>'],
    ])('rejects inline event handler (%s) without echoing handler text', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain inline event handler attributes');
        expect(result.stdout).not.toContain('xss-secret');
      });
    });

    it('rejects <base> elements that violate CSP base-uri none without echoing href', async () => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `<base href="https://evil.invalid/base-secret/">\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain a <base> element');
        expect(result.stdout).not.toContain('base-secret');
      });
    });

    it.each([
      ['refresh', '<meta http-equiv="refresh" content="0;url=https://evil.invalid/redir-secret">'],
      [
        'Content-Security-Policy',
        '<meta http-equiv=" Content-Security-Policy " content="default-src *">',
      ],
      [
        'Content-Security-Policy-Report-Only',
        '<meta http-equiv="Content-Security-Policy-Report-Only" content="default-src *">',
      ],
    ])('rejects http-equiv %s meta tags without echoing content', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html must not contain http-equiv refresh or content-security-policy meta tags',
        );
        expect(result.stdout).not.toContain('redir-secret');
      });
    });

    it.each([
      ['preload', '<link rel="preload" as="script" href="/assets/lazy-dddddddd.js">'],
      ['prefetch', '<link rel="prefetch" href="/assets/lazy-dddddddd.js">'],
      ['preconnect', '<link rel="preconnect" href="https://cdn.example.invalid">'],
      ['dns-prefetch', '<link rel="DNS-PREFETCH" href="//cdn.example.invalid">'],
      ['prerender', '<link rel="prerender" href="/dashboard">'],
    ])('rejects unverified %s link tags', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html must not contain unverified preload, prefetch, preconnect, dns-prefetch, or prerender links',
        );
      });
    });

    it.each([
      ['external https icon', '<link rel="icon" href="https://cdn.example.invalid/tracker-secret.svg">'],
      ['protocol-relative icon', '<link rel="icon" href="//cdn.example.invalid/tracker-secret.svg">'],
      ['javascript scheme icon', '<link rel="icon" href="javascript:alert(\'tracker-secret\')">'],
      ['traversal icon path', '<link rel="icon" href="/../tracker-secret.svg">'],
      ['relative non-root manifest', '<link rel="manifest" href="tracker-secret.webmanifest">'],
      ['empty icon href', '<link rel="icon" href="">'],
    ])('rejects %s without echoing untrusted href text', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html link elements must use same-origin root-relative href paths',
        );
        expect(result.stdout).not.toContain('tracker-secret');
      });
    });

    it.each([
      ['SVG inline script', '<svg><script>alert("svg-secret")</script></svg>'],
      ['SVG external script', '<svg><script href="https://evil.invalid/svg-secret.js"></script></svg>'],
      ['SVG inline style', '<svg><style>svg { fill: red; /* svg-secret */ }</style></svg>'],
      ['MathML script', '<math><script>alert("svg-secret")</script></math>'],
    ])('rejects foreign-namespace %s without echoing untrusted text', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html must not contain foreign-namespace script or style elements',
        );
        expect(result.stdout).not.toContain('svg-secret');
      });
    });

    it.each([
      ['un-nonced classic script', '<script>window.__evil = "inline-secret";</script>'],
      ['hardcoded nonce classic script', '<script nonce="static123">window.__evil = "inline-secret";</script>'],
      ['text/javascript without nonce', '<script type="text/javascript">window.__evil = "inline-secret";</script>'],
    ])('rejects %s before Go nonce stamping without echoing script text', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html inline bootstrap script must carry nonce="__CSP_NONCE__"',
        );
        expect(result.stdout).not.toContain('inline-secret');
      });
    });

    it('rejects multiple inline bootstrap scripts even when both carry __CSP_NONCE__', async () => {
      await withFixture(async (f) => {
        f.transformHTML = (html) =>
          `<script nonce="__CSP_NONCE__">window.__a = 1;</script>\n` +
          `<script nonce="__CSP_NONCE__">window.__b = 2;</script>\n` +
          html;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must contain at most one inline bootstrap script');
      });
    });

    it.each([
      ['speculationrules', '<script type="speculationrules">{"prerender":[{"urls":["/secret"]}]}</script>'],
      ['application/json', '<script type="application/json">{"token":"inline-secret"}</script>'],
    ])('rejects unexpected inline script type %s without echoing body', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain unexpected inline script types');
        expect(result.stdout).not.toContain('inline-secret');
      });
    });

    it.each([
      ['un-nonced style', '<style>body { color: red; }</style>'],
      ['hardcoded nonce style', '<style nonce="fixed">body { color: red; }</style>'],
    ])('rejects %s in built index.html', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html inline style elements must carry nonce="__CSP_NONCE__"',
        );
      });
    });

    it('rejects multiple inline style blocks in built index.html', async () => {
      await withFixture(async (f) => {
        f.transformHTML = (html) =>
          `<style nonce="__CSP_NONCE__">html { background: #fff; }</style>\n` +
          `<style nonce="__CSP_NONCE__">body { margin: 0; }</style>\n` +
          html;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must contain at most one inline style block');
      });
    });

    it.each([
      ['CSS @import', '<style nonce="__CSP_NONCE__">@import url("https://cdn.example.invalid/style-secret.css");</style>'],
      ['comment-obfuscated @import', '<style nonce="__CSP_NONCE__">/* c */@IMPORT "https://cdn.example.invalid/style-secret.css";</style>'],
      ['external https url()', '<style nonce="__CSP_NONCE__">body { background: url(https://cdn.example.invalid/style-secret.png); }</style>'],
      ['protocol-relative url()', '<style nonce="__CSP_NONCE__">body { background: url("//cdn.example.invalid/style-secret.png"); }</style>'],
      ['data: url()', '<style nonce="__CSP_NONCE__">body { background: url(data:image/svg+xml;base64,style-secret); }</style>'],
    ])('rejects inline style with %s without echoing CSS text', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${tag}\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html inline style must not contain @import or external/dangerous url() references',
        );
        expect(result.stdout).not.toContain('style-secret');
      });
    });

    it.each([
      ['iframe', '<iframe src="/embed-secret"></iframe>'],
      ['object', '<object data="/plugin-secret.swf"></object>'],
      ['embed', '<embed src="/plugin-secret.swf">'],
      ['applet', '<applet code="Secret.class"></applet>'],
    ])('rejects embedded %s element without echoing attributes', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html must not contain embedded frame or plugin elements (iframe, object, embed, applet)',
        );
        expect(result.stdout).not.toContain('secret');
      });
    });

    it('rejects http-equiv set-cookie meta tags without echoing cookie value', async () => {
      await withFixture(async (f) => {
        f.transformHTML = (html) =>
          `<meta http-equiv="Set-Cookie" content="session=cookie-secret; Path=/">\n${html}`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain http-equiv set-cookie meta tags');
        expect(result.stdout).not.toContain('cookie-secret');
      });
    });

    it('rejects srcdoc attributes in built index.html without echoing markup', async () => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}<div srcdoc="<script>alert('srcdoc-secret')</script>"></div>\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain('index.html must not contain srcdoc attributes');
        expect(result.stdout).not.toContain('srcdoc-secret');
      });
    });

    it.each([
      ['anchor javascript: href', '<a href="javascript:alert(\'url-secret\')">open</a>'],
      ['control-padded javascript: href', '<a href=" \tjava\nscript:alert(\'url-secret\')">open</a>'],
      ['form vbscript: action', '<form action="vbscript:msgbox(\'url-secret\')"></form>'],
      ['image data: src', '<img src="data:image/svg+xml,<svg id=\'url-secret\'/>" alt="">'],
      ['svg xlink:href javascript:', '<svg><a xlink:href="javascript:alert(\'url-secret\')"></a></svg>'],
    ])('rejects dangerous URL attribute (%s) without echoing value', async (_name, tag) => {
      await withFixture(async (f) => {
        f.transformHTML = (html) => `${html}${tag}\n`;
        const result = await f.run();
        expect(result.status).toBe(1);
        expect(result.stdout).toContain(
          'index.html must not contain javascript:, vbscript:, or data: URL attributes',
        );
        expect(result.stdout).not.toContain('url-secret');
      });
    });

    it.each(['assets/index-aaaaaaaa.js.map', 'assets/index-eeeeeeee.css.map', 'app.js.MAP'])(
      'rejects leaked source map file %s in dist/',
      async (mapPath) => {
        await withFixture(async (f) => {
          writeFileSync(path.join(f.root, 'dist', mapPath), '{"version":3}\n');
          const result = await f.run();
          expect(result.status).toBe(1);
          expect(result.stdout).toContain('dist/ must not contain source map (.map) files');
        });
      },
    );

    it.skipIf(process.platform === 'win32')(
      'rejects symlinked files outside dist/assets/ inside dist/',
      async () => {
        await withFixture(async (f) => {
          const outside = path.join(f.root, 'outside-secret.md');
          writeFileSync(outside, 'secret outside dist\n');
          mkdirSync(path.join(f.root, 'dist/docs'), { recursive: true });
          symlinkSync(outside, path.join(f.root, 'dist/docs/secret.md'));
          const result = await f.run();
          expect(result.status).toBe(1);
          expect(result.stdout).toContain('dist/ contains an unreadable or irregular entry');
        });
      },
    );
  },
);
