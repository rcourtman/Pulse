import { expect, it, vi } from 'vitest';

const markdownLibraryLoaded = vi.hoisted(() => vi.fn());
vi.mock('marked', async (importOriginal) => {
  markdownLibraryLoaded('marked');
  return importOriginal();
});
vi.mock('dompurify', async (importOriginal) => {
  markdownLibraryLoaded('dompurify');
  return importOriginal();
});

// Every page waits for what the app shell imports. The markdown parser and the
// HTML sanitizer were half of its library bytes, and only release notes, the
// docs viewer and the Assistant use them.
it('starts the app without loading the markdown libraries', async () => {
  await import('@/App');
  expect(markdownLibraryLoaded).not.toHaveBeenCalled();
}, 60_000);
