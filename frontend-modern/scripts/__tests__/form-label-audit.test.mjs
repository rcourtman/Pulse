import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { createCliRunner, warmModuleCompileCache } from './cli-test-runner.mjs';

const frontendRoot = process.cwd();
const auditPath = path.join(frontendRoot, 'scripts', 'form-label-audit.mjs');
const runNodeCli = createCliRunner();
// Keep every invocation a fresh process running the real CLI, but do not
// recompile TypeScript's identical compiler graph for every fixture. Node's
// cache contains bytecode, never module state or audit results. Start it empty
// for this suite and remove it after all children have settled.
const compileCache = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-form-label-bytecode-'));
const childEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
const FORM_LABEL_WARMUP_SCRIPT = "import 'typescript';";

const runAudit = async (source) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-form-label-audit-'));
  fs.mkdirSync(path.join(root, 'src', 'nested'), { recursive: true });
  fs.writeFileSync(path.join(root, 'src', 'nested', 'Fixture.tsx'), source);
  try {
    return await runNodeCli([auditPath], { cwd: root, env: childEnv, timeout: 20_000 });
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
};

// Keep platform DOM checks synchronous and self-cleaning before any await so
// concurrent CLI tests never share or interleave document.body state.
const withTemporaryDom = (html, assertDom) => {
  const container = document.createElement('div');
  container.innerHTML = html;
  document.body.appendChild(container);
  try {
    assertDom(container);
  } finally {
    container.remove();
  }
};

beforeAll(async () => {
  await warmModuleCompileCache(frontendRoot, childEnv, FORM_LABEL_WARMUP_SCRIPT, 20_000);
}, 25_000);

afterAll(() => {
  fs.rmSync(compileCache, { recursive: true, force: true });
});

describe.concurrent('form label audit', { timeout: 30_000 }, () => {
  it.each(['wrapped', 'targeted'])(
    'rejects a %s hidden-only field that the native label cannot control',
    async (association) => {
      // Exercise the platform association too, not only the audit's wording.
      withTemporaryDom(
        association === 'wrapped'
          ? '<label>User ID<input type="hidden"></label>'
          : '<label for="user">User ID</label><input type="hidden" id="user">',
        (container) => {
          expect(container.querySelector('label').control).toBeNull();
        },
      );
      const source =
        association === 'wrapped'
          ? 'export const Field = () => <label>User ID<input type="hidden" /></label>;'
          : 'export const Field = () => <><label for="user">User ID</label><input type="hidden" id="user" /></>;';

      const result = await runAudit(source);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('src/nested/Fixture.tsx:1:');
      expect(result.stderr).toContain('hidden inputs are not labelable');
    },
  );

  it.each(['"hidden"', '"HiDdEn"', "{'hidden'}", '{"hidden"}', '{`hidden`}', "{('hidden')}"])(
    'recognizes a static hidden type %s in both native association forms',
    async (type) => {
      const result = await runAudit(`export const Field = () => <>
        <label>User ID<input type=${type} /></label>
        <label htmlFor="user">User ID</label><input id="user" type=${type}></input>
      </>;`);

      expect(result.status).toBe(1);
      expect(result.stderr.match(/hidden inputs are not labelable/g)).toHaveLength(2);
    },
  );

  it.each(['button', 'input', 'meter', 'output', 'progress', 'select', 'textarea'])(
    'keeps accepting wrapped and targeted native %s controls',
    async (tag) => {
      const result = await runAudit(`export const Field = () => <>
        <label>Value<${tag} /></label>
        <label for="value">Value</label><${tag} id="value" />
      </>;`);

      expect(result.status).toBe(0);
      expect(result.stdout).toContain('Form label audit passed (1 TSX files checked).');
      expect(result.stderr).toBe('');
    },
  );

  it('finds a visible control after an unlabelable hidden descendant', async () => {
    withTemporaryDom(
      '<label>User ID<input type="hidden"><span><input type="text"></span></label>',
      (container) => {
        expect(container.querySelector('label').control).toBe(
          container.querySelector('input[type=text]'),
        );
      },
    );
    const result = await runAudit(`export const Field = () => (
      <label>User ID<input type="hidden" /><span><input type="text" /></span></label>
    );`);

    expect(result.status).toBe(0);
  });

  it('does not use an unrelated visible input to validate a hidden explicit target', async () => {
    const result = await runAudit(`export const Field = () => <>
      <label for="secret">User ID<input type="text" /></label>
      <input id="secret" type="hidden" />
    </>;`);

    expect(result.status).toBe(1);
  });

  it('rejects a hidden type that overrides a preceding spread', async () => {
    const result = await runAudit(
      'export const Field = (props) => <label>User ID<input {...props} type="hidden" /></label>;',
    );

    expect(result.status).toBe(1);
  });

  it.each([
    'type="text"',
    'type=" hidden "',
    'type={inputType}',
    'type="hidden" {...props}',
    'type',
    '',
  ])('does not invent a hidden runtime type from %s', async (attributes) => {
    const result = await runAudit(
      `export const Field = () => <label>User ID<input ${attributes} /></label>;`,
    );

    expect(result.status).toBe(0);
  });

  it('still rejects labels with no control or a missing target', async () => {
    const result = await runAudit(`export const Field = () => <>
      <label>Missing control</label><label for="absent">Missing target</label>
      <input id="other" />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/label must target/g)).toHaveLength(2);
    expect(result.stderr).toContain('native <input> must have an accessible name');
  });

  it('matches static JSX string expressions between label for/htmlFor and control id', async () => {
    const result = await runAudit(`export const Field = () => <>
      <label for={'host-name'}>Host</label>
      <input id="host-name" type="text" />
      <label htmlFor="port-num">Port</label>
      <input id={\`port-num\`} type="number" />
    </>;`);

    expect(result.status).toBe(0);
    expect(result.stderr).toBe('');
  });

  it.each(['input', 'select', 'textarea'])(
    'rejects a placeholder-only or unnamed native <%s> control',
    async (tag) => {
      const result = await runAudit(
        `export const Field = () => <${tag} placeholder="Search..." aria-label="   " />;`,
      );

      expect(result.status).toBe(1);
      expect(result.stderr).toContain(`native <${tag}> must have an accessible name`);
    },
  );

  it('rejects a control nested inside a label whose explicit for targets a different ID', async () => {
    const result = await runAudit(`export const Field = () => <>
      <label for="first">First<input id="second" type="text" /></label>
      <input id="first" type="text" />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('native <input> must have an accessible name');
  });

  it('accepts controls named via aria-label, aria-labelledby, title, spread props, or non-text input types', async () => {
    const result = await runAudit(`export const Fields = (props) => <>
      <input type="text" aria-label="Search hosts" />
      <select aria-labelledby="region-heading" />
      <textarea title="Patrol context note" />
      <input type="text" {...props} />
      <input type="hidden" value="csrf" />
      <input type="submit" value="Save" />
      <input type="image" src="/go.png" alt="Go" />
    </>;`);

    expect(result.status).toBe(0);
    expect(result.stderr).toBe('');
  });

  it('rejects an image input without alt or ARIA name', async () => {
    const result = await runAudit(`export const Field = () => <input type="image" src="/go.png" />;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('native <input> must have an accessible name');
  });

  it('rejects icon-only or aria-hidden-only buttons and links without a name', async () => {
    const result = await runAudit(`
      import { RefreshCw, ExternalLink } from 'lucide-solid';
      export const Controls = (props) => <>
        <button type="button"><RefreshCw /></button>
        <button type="button"><svg><path d="M0 0h10v10z" /></svg></button>
        <button type="button"><span aria-hidden="true">×</span></button>
        <button type="button">{props.busy ? <RefreshCw /> : <ExternalLink />}</button>
        <button type="button"><Show when={props.busy} fallback={<RefreshCw />}><ExternalLink /></Show></button>
        <button type="button"><img src="/icon.png" alt="" /></button>
        <a href="/docs"><ExternalLink /></a>
      </>;
    `);

    expect(result.status).toBe(1);
    expect(
      result.stderr.match(/native <button> must have visible text or an accessible name/g),
    ).toHaveLength(6);
    expect(
      result.stderr.match(/native <a> must have visible link text or an accessible name/g),
    ).toHaveLength(1);
  });

  it('accepts buttons and links named via text, sr-only, SVG title, img alt, or ARIA', async () => {
    const result = await runAudit(`
      import { RefreshCw, ExternalLink } from 'lucide-solid';
      export const Controls = (props) => <>
        <button type="button" aria-label="Refresh status"><RefreshCw /></button>
        <button type="button" title="Close dialog"><svg><path d="M0 0h10v10z" /></svg></button>
        <button type="button"><span class="sr-only">Close</span><span aria-hidden="true">×</span></button>
        <button type="button"><svg><title>Reload</title><path d="M0 0h10v10z" /></svg></button>
        <button type="button"><img src="/logo.png" alt="Pulse home" /></button>
        <button type="button">{props.busy ? 'Saving...' : <RefreshCw />}</button>
        <button type="button" {...props}><RefreshCw /></button>
        <a href="/docs" aria-label="Open documentation"><ExternalLink /></a>
        <a href="/docs"><ExternalLink /> Docs</a>
        <a id="section-anchor" />
      </>;
    `);

    expect(result.status).toBe(0);
    expect(result.stderr).toBe('');
  });

  it('rejects a native button inside a form without a valid explicit type', async () => {
    // Confirm HTML default behavior: omitting or using an invalid type submits the form.
    withTemporaryDom(
      '<form><button>Cancel</button><button type="bogus">Reset</button></form>',
      (container) => {
        const [untypedButton, invalidTypeButton] = container.querySelectorAll('button');
        expect(untypedButton.type).toBe('submit');
        expect(invalidTypeButton.type).toBe('submit');
      },
    );

    const result = await runAudit(`export const Form = () => (
      <form>
        <button>Cancel</button>
        <button type="bogus">Reset</button>
        <button type="button">Close</button>
        <button type="submit">Save</button>
        <button type="reset">Clear</button>
      </form>
    );`);

    expect(result.status).toBe(1);
    expect(
      result.stderr.match(/native <button> inside <form> must specify an explicit type/g),
    ).toHaveLength(2);
  });

  it('accepts standalone buttons and form buttons with valid or dynamic type', async () => {
    const result = await runAudit(`export const Form = (props) => <>
      <button>Standalone action</button>
      <form>
        <button type="button">Cancel</button>
        <button type={props.buttonType}>Dynamic</button>
        <button {...props}>Spread</button>
      </form>
    </>;`);

    expect(result.status).toBe(0);
    expect(result.stderr).toBe('');
  });

  it('rejects nested native button and anchor elements', async () => {
    const result = await runAudit(`export const Nested = () => <>
      <button type="button">Outer <a href="/details">Inner link</a></button>
      <a href="/outer">Outer <button type="button">Inner button</button></a>
      <button type="button">Outer <button type="button">Inner button</button></button>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('native <a> must not be nested inside <button>');
    expect(result.stderr).toContain('native <button> must not be nested inside <a>');
    expect(result.stderr).toContain('native <button> must not be nested inside <button>');
  });

  it('rejects native img elements missing alt unless aria-hidden or spread', async () => {
    const result = await runAudit(`export const Images = (props) => <>
      <img src="/broken.png" />
      <img src="/boolean-alt.png" alt />
      <img src="/decorative.png" alt="" />
      <img src="/meaningful.png" alt="Node topology" />
      <img src="/hidden.png" aria-hidden="true" />
      <img src="/spread.png" {...props} />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/native <img> must specify an alt attribute/g)).toHaveLength(2);
  });

  it('rejects target=_blank links without rel noopener while allowing safe rel', async () => {
    const result = await runAudit(`export const Links = (props) => <>
      <a href="https://example.com" target="_blank">Missing rel</a>
      <a href="https://example.com" target="_blank" rel="external">Missing noopener</a>
      <a href="https://example.com" {...props} target="_blank" rel="external">Overrides spread</a>
      <a href="https://example.com" target="_blank" rel="noopener noreferrer">Safe static</a>
      <a href="https://example.com" target="_blank" rel={props.rel}>Dynamic rel</a>
      <a href="https://example.com" {...props} target="_blank">Spread may provide rel</a>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/native <a target="_blank"> must include rel=/g)).toHaveLength(3);
  });

  it('requires accessible names on role=dialog and role=alertdialog elements', async () => {
    const result = await runAudit(`export const Dialogs = (props) => <>
      <div role="dialog">Unnamed dialog</div>
      <div role="alertdialog" aria-label="   ">Blank label</div>
      <div role="dialog" aria-label="Edit node">Named via aria-label</div>
      <div role="alertdialog" aria-labelledby="confirm-title">Named via aria-labelledby</div>
      <div role="dialog" title="Help popover">Named via title</div>
      <div role="dialog" aria-hidden="true">Hidden</div>
      <div role="dialog" {...props}>Spread</div>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('element with role="dialog" must have an accessible name');
    expect(result.stderr).toContain('element with role="alertdialog" must have an accessible name');
    expect(
      result.stderr.match(
        /element with role="(?:dialog|alertdialog)" must have an accessible name/g,
      ),
    ).toHaveLength(2);
  });

  it('requires native iframe elements to specify a non-empty title or ARIA name', async () => {
    const result = await runAudit(`export const Frames = (props) => <>
      <iframe src="/embed" />
      <iframe src="/embed" title="   " />
      <iframe src="/embed" title="Console view" />
      <iframe src="/embed" aria-label="Metrics frame" />
      <iframe src="/embed" aria-labelledby="frame-heading" />
      <iframe src="/embed" aria-hidden="true" />
      <iframe src="/embed" {...props} />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/native <iframe> must specify a non-empty title/g)).toHaveLength(2);
  });

  it('rejects javascript:, vbscript:, and data: URLs and iframe srcDoc in JSX while allowing relative and https URLs', async () => {
    const result = await runAudit(`export const Links = (props) => <>
      <a href="javascript:alert(1)">Bad link</a>
      <a href="  JaVaScRiPt:void(0)">Whitespace obfuscated</a>
      <a href={\`javascript:\${props.code}\`}>Template scheme</a>
      <a href="vbscript:msgbox(1)">VBScript link</a>
      <a href="data:text/html,<script>alert(1)</script>">Data HTML link</a>
      <a href="data:text/plain,hello">Data plain text link</a>
      <iframe title="Data SVG frame" src="data:image/svg+xml,<svg onload=alert(1)>" />
      <img src="data:image/png;base64,AAAA" alt="Inline PNG data URI" />
      <iframe title="Raw srcDoc" srcDoc="<p>raw</p>" />
      <iframe title="Lowercase srcdoc" srcdoc="<p>raw</p>" />
      <form action="javascript:submit()"><button type="submit" formAction="javascript:go()">Go</button></form>
      <iframe title="Bad frame" src="javascript:alert(1)" />
      <a href="https://example.com/docs">Safe https</a>
      <a href="/settings/security">Safe relative</a>
      <a href={props.href}>Dynamic</a>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/must not use a javascript: URL/g)).toHaveLength(6);
    expect(result.stderr.match(/must not use a data: URL/g)).toHaveLength(4);
    expect(result.stderr).toContain('JSX href must not use a javascript: URL');
    expect(result.stderr).toContain('JSX href must not use a vbscript: URL');
    expect(result.stderr).toContain('JSX href must not use a data: URL');
    expect(result.stderr).toContain('JSX src must not use a data: URL');
    expect(result.stderr).toContain('JSX action must not use a javascript: URL');
    expect(result.stderr).toContain('JSX formAction must not use a javascript: URL');
    expect(result.stderr).toContain('JSX src must not use a javascript: URL');
    expect(result.stderr.match(/native <iframe> must not use srcDoc\/srcdoc/g)).toHaveLength(2);
    expect(result.stderr).not.toContain('https://example.com/docs');
    expect(result.stderr).not.toContain('/settings/security');
  });

  it('rejects target=_blank forms and areas missing rel noopener while allowing safe rel', async () => {
    const result = await runAudit(`export const Targets = () => <>
      <form action="/export" target="_blank"><button type="submit">Export</button></form>
      <form action="/export" target="_blank" rel="external"><button type="submit">Export</button></form>
      <form action="/export" target="_blank" rel="noopener noreferrer"><button type="submit">Safe</button></form>
      <area href="https://example.com" alt="Zone" target="_blank" />
      <area href="https://example.com" alt="Safe zone" target="_blank" rel="noopener noreferrer" />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/native <form target="_blank"> must include rel=/g)).toHaveLength(2);
    expect(result.stderr.match(/native <area target="_blank"> must include rel=/g)).toHaveLength(1);
  });

  it('rejects focusable elements that are aria-hidden or nested inside aria-hidden ancestors (WCAG 4.1.2)', async () => {
    const result = await runAudit(`export const HiddenFocus = () => <>
      <button type="button" aria-hidden="true">Hidden button</button>
      <div aria-hidden="true"><a href="/nodes">Hidden link</a></div>
      <div aria-hidden="true"><span tabIndex={0}>Hidden focusable span</span></div>
      <button type="button" aria-hidden="true" tabIndex={-1}>Removed from tab order</button>
      <button type="button" aria-hidden="true" disabled>Disabled hidden button</button>
      <div aria-hidden="true"><input type="hidden" value="1" /><span>Decorative text</span></div>
    </>;`);

    expect(result.status).toBe(1);
    expect(
      result.stderr.match(/must not be aria-hidden="true" or nested inside an aria-hidden="true"/g),
    ).toHaveLength(3);
    expect(result.stderr).toContain('focusable <button>');
    expect(result.stderr).toContain('focusable <a>');
    expect(result.stderr).toContain('focusable <span>');
  });

  it('requires accessible names on native svg elements with role=img', async () => {
    const result = await runAudit(`export const Icons = (props) => <>
      <svg role="img"><path d="M0 0" /></svg>
      <svg role="img" aria-label="   " />
      <svg role="img" aria-label="Healthy status"><path d="M0 0" /></svg>
      <svg role="img"><title>Healthy status</title><path d="M0 0" /></svg>
      <svg role="img" aria-hidden="true" />
      <svg role="img" {...props} />
      <svg aria-hidden="true"><path d="M0 0" /></svg>
    </>;`);

    expect(result.status).toBe(1);
    expect(
      result.stderr.match(/native <svg role="img"> must have an accessible name/g),
    ).toHaveLength(2);
  });

  it('rejects plugin/CSP-hostile JSX tags, raw outerHTML/dangerouslySetInnerHTML props, and xlink:href dangerous URLs', async () => {
    const result = await runAudit(`export const UnsafeMarkup = () => <>
      <script src="https://evil.example/app.js" />
      <object data="https://example.com/plugin.swf" />
      <embed src="https://example.com/movie.swf" />
      <applet code="Legacy.class" />
      <base href="https://evil.example/" />
      <meta http-equiv="refresh" content="0;url=https://evil.example/" />
      <meta httpEquiv="Content-Security-Policy" content="default-src *" />
      <meta http-equiv="Set-Cookie" content="session=1" />
      <div outerHTML="<p>raw</p>" />
      <div dangerouslySetInnerHTML={{ __html: '<p>raw</p>' }} />
      <svg aria-hidden="true"><a xlink:href="javascript:alert(1)"><rect /></a></svg>
      <svg aria-hidden="true"><a xlinkHref="data:image/svg+xml,<svg/>"><rect /></a></svg>
      <meta name="description" content="Safe metadata" />
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('native <script> is forbidden');
    expect(result.stderr).toContain('native <object> is forbidden');
    expect(result.stderr).toContain('native <embed> is forbidden');
    expect(result.stderr).toContain('native <applet> is forbidden');
    expect(result.stderr).toContain('native <base> is forbidden');
    expect(result.stderr).toContain('native <meta http-equiv="refresh"> is forbidden');
    expect(result.stderr).toContain(
      'native <meta http-equiv="content-security-policy"> is forbidden',
    );
    expect(result.stderr).toContain('native <meta http-equiv="set-cookie"> is forbidden');
    expect(result.stderr).toContain('JSX outerHTML must not be used');
    expect(result.stderr).toContain('JSX dangerouslySetInnerHTML must not be used');
    expect(result.stderr).toContain('JSX xlink:href must not use a javascript: URL');
    expect(result.stderr).toContain('JSX xlinkHref must not use a data: URL');
    expect(result.stderr).not.toContain('description');
  });

  it('requires keyboard support and accessible names on non-native role=button/link elements and required ARIA states on tab/option/switch/checkbox roles', async () => {
    const result = await runAudit(`export const Widgets = (props) => <>
      <div role="button" onClick={props.onClick}>Clickable div missing keyboard</div>
      <span role="link" tabIndex={0} onClick={props.onClick}>Link missing key handler</span>
      <div role="button" tabIndex={0} onKeyDown={props.onKeyDown}><svg aria-hidden="true" /></div>
      <div role="button" tabIndex={0} onKeyDown={props.onKeyDown} aria-label="Expand details" />
      <button type="button" role="tab">Unselected tab</button>
      <button type="button" role="tab" aria-selected="true">Selected tab</button>
      <button type="button" role="option">Unselected option</button>
      <button type="button" role="option" aria-selected={props.selected}>Selected option</button>
      <button type="button" role="switch">Unchecked switch</button>
      <button type="button" role="switch" aria-checked={props.enabled}>Checked switch</button>
      <div role="checkbox">Unchecked box</div>
      <div role="checkbox" aria-checked="false">Checked box</div>
      <button type="button" role="tab" {...props}>Spread tab</button>
      <div aria-hidden="true"><details><summary>Hidden summary</summary></details></div>
      <div aria-hidden="true"><iframe title="Hidden frame" src="/embed" /></div>
      <div aria-hidden="true"><area href="/zone" alt="Hidden zone" /></div>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr.match(/must include tabIndex and a keyboard handler/g)).toHaveLength(2);
    expect(
      result.stderr.match(
        /non-native <div role="button"> must have visible text or an accessible name/g,
      ),
    ).toHaveLength(1);
    expect(result.stderr).toContain('element with role="tab" must specify aria-selected');
    expect(result.stderr).toContain('element with role="option" must specify aria-selected');
    expect(result.stderr).toContain('element with role="switch" must specify aria-checked');
    expect(result.stderr).toContain('element with role="checkbox" must specify aria-checked');
    expect(result.stderr).toContain('focusable <summary> must not be aria-hidden="true"');
    expect(result.stderr).toContain('focusable <iframe> must not be aria-hidden="true"');
    expect(result.stderr).toContain('focusable <area> must not be aria-hidden="true"');
  });

  it('requires aria-checked on radio/menuitem checkable roles, accessible names on widget roles, and rejects nested form/role controls', async () => {
    const result = await runAudit(`export const ExtendedWidgets = (props) => <>
      <button type="button" role="radio">Unchecked radio</button>
      <button type="button" role="radio" aria-checked="true">Checked radio</button>
      <button type="button" role="menuitemcheckbox">Unchecked menu item</button>
      <button type="button" role="menuitemcheckbox" aria-checked={props.checked}>Checked menu item</button>
      <button type="button" role="menuitemradio">Unchecked menu radio</button>
      <button type="button" role="menuitemradio" aria-checked="false">Checked menu radio</button>
      <div role="progressbar" aria-valuenow={50} />
      <div role="progressbar" aria-label="Upload progress" aria-valuenow={50} />
      <div role="meter" aria-valuenow={70} />
      <div role="meter" aria-labelledby="cpu-heading" aria-valuenow={70} />
      <div role="slider" aria-valuenow={3} />
      <div role="spinbutton" aria-valuenow={5} />
      <div role="tablist" />
      <div role="tablist" aria-label="Views" />
      <div role="radiogroup" />
      <div role="radiogroup" aria-label="Scope" />
      <button type="button">Filter <input aria-label="Filter value" /></button>
      <a href="/nodes">Scope <select aria-label="Scope"><option>All</option></select></a>
      <button type="button">Notes <textarea aria-label="Notes" /></button>
      <a href="/nodes"><span role="button" tabIndex={0} onKeyDown={props.onKeyDown}>Action</span></a>
      <button type="button">Safe hidden <input type="hidden" value="1" /></button>
    </>;`);

    expect(result.status).toBe(1);
    expect(result.stderr).toContain('element with role="radio" must specify aria-checked');
    expect(result.stderr).toContain(
      'element with role="menuitemcheckbox" must specify aria-checked',
    );
    expect(result.stderr).toContain('element with role="menuitemradio" must specify aria-checked');
    expect(result.stderr).toContain('element with role="progressbar" must have an accessible name');
    expect(result.stderr).toContain('element with role="meter" must have an accessible name');
    expect(result.stderr).toContain('element with role="slider" must have an accessible name');
    expect(result.stderr).toContain('element with role="spinbutton" must have an accessible name');
    expect(result.stderr).toContain('element with role="tablist" must have an accessible name');
    expect(result.stderr).toContain('element with role="radiogroup" must have an accessible name');
    expect(result.stderr).toContain('native <input> must not be nested inside <button>');
    expect(result.stderr).toContain('native <select> must not be nested inside <a>');
    expect(result.stderr).toContain('native <textarea> must not be nested inside <button>');
    expect(result.stderr).toContain('interactive <span role="button"> must not be nested inside <a>');
    expect(result.stderr).not.toContain('Safe hidden');
  });
  // Every case runs the real audit CLI, which compiles fixtures with
  // TypeScript, in one or more fresh Node children. Vitest's 5-second default
  // timed out a healthy child under parallel load.
});
