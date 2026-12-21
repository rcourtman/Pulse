import { describe, expect, it } from 'vitest';
import { createGuideFixture, renderSharedGuideArticle } from './guideFixture';

describe('guideFixture shared doc rendering', () => {
  it('returns isolated clones and preserves distinct raw vs stripped sources for the same guide', () => {
    const raw = '# Example Guide\n\nSee [API](API.md#auth).\n';
    const stripped = 'See [API](API.md#auth).\n';

    const firstRaw = renderSharedGuideArticle('EXAMPLE', raw);
    const firstStripped = renderSharedGuideArticle('EXAMPLE', stripped);
    expect(firstRaw.querySelector('h1')?.textContent).toBe('Example Guide');
    expect(firstStripped.querySelector('h1')).toBeNull();

    // Mutating one returned DOM subtree must not leak into subsequent callers.
    firstRaw.innerHTML = '<p>mutated</p>';
    const secondRaw = renderSharedGuideArticle('EXAMPLE', raw);
    expect(secondRaw.querySelector('h1')?.textContent).toBe('Example Guide');
    expect(secondRaw.querySelector('a[href="/docs/API#auth"]')?.hasAttribute('data-doc-link')).toBe(
      true,
    );

    const fixture = createGuideFixture((name) => (name === 'EXAMPLE' ? stripped : raw));
    expect(fixture('EXAMPLE').querySelector('h1')).toBeNull();
    expect(fixture('OTHER').querySelector('h1')?.textContent).toBe('Example Guide');
  });
});
