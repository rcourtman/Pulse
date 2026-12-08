import { renderDocMarkdown } from '../docMarkdown';

const sharedGuides = new Map<string, Map<string, HTMLElement>>();

/**
 * Render a complete shipped guide or markdown excerpt once per exact
 * (name, source) pair in this test worker. Clones keep assertions isolated;
 * distinct raw/stripped or updated sources keep independent cache entries
 * instead of evicting one another.
 * This is not a production renderer cache or an excerpt of the tested guide.
 */
export function renderSharedGuideArticle(name: string, source: string): HTMLElement {
  let bySource = sharedGuides.get(name);
  if (!bySource) {
    bySource = new Map();
    sharedGuides.set(name, bySource);
  }
  let article = bySource.get(source);
  if (!article) {
    article = document.createElement('article');
    article.innerHTML = renderDocMarkdown(source, name);
    bySource.set(source, article);
  }
  return article.cloneNode(true) as HTMLElement;
}

export function createGuideFixture(readSource: (name: string) => string) {
  return (name: string): HTMLElement => renderSharedGuideArticle(name, readSource(name));
}
