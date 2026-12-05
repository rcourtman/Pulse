import { renderDocMarkdown } from '../docMarkdown';

const sharedGuides = new Map<string, { source: string; article: HTMLElement }>();

/**
 * Render a complete shipped guide once per exact source in this test worker.
 * Clones keep assertions isolated; source/path changes invalidate the fixture.
 * This is not a production renderer cache or an excerpt of the tested guide.
 */
export function createGuideFixture(readSource: (name: string) => string) {
  return (name: string): HTMLElement => {
    const source = readSource(name);
    let guide = sharedGuides.get(name);
    if (!guide || guide.source !== source) {
      const article = document.createElement('article');
      article.innerHTML = renderDocMarkdown(source, name);
      guide = { source, article };
      sharedGuides.set(name, guide);
    }
    return guide.article.cloneNode(true) as HTMLElement;
  };
}
