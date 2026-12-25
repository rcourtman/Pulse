import { Show, createMemo } from 'solid-js';
import { renderMarkdown } from '@/components/AI/aiChatUtils';
import { normalizeReleaseVersion } from '@/components/updateVersion';
import { extractHighlights } from '@/components/whatsNewModel';

// Curated customer-facing improvements from the upcoming release help answer
// "is this update worth taking now?" without leaving for GitHub. Historical
// `Highlights` notes remain supported. Empty notes stay hidden.
export default function UpdateHighlights(props: { releaseNotes?: string; version?: string }) {
  const highlightsHtml = createMemo(() => {
    const highlights = props.releaseNotes ? extractHighlights(props.releaseNotes) : null;
    return highlights ? renderMarkdown(highlights) : '';
  });

  return (
    <Show when={highlightsHtml()}>
      <div class="mt-2 p-3 rounded-md border bg-blue-100 dark:bg-blue-950/25 border-blue-300 dark:border-blue-700 text-blue-800 dark:text-blue-200">
        <div class="font-medium mb-1">What's new in v{normalizeReleaseVersion(props.version)}</div>
        <div
          class="max-h-40 overflow-y-auto [&_ul]:list-disc [&_ul]:pl-4 [&_ol]:list-decimal [&_ol]:pl-4 [&_li]:mt-0.5 [&_p]:mt-1 [&_a]:underline [&_code]:font-mono [&_code]:text-xs"
          // eslint-disable-next-line solid/no-innerhtml -- renderMarkdown sanitizes via DOMPurify
          innerHTML={highlightsHtml()}
        />
      </div>
    </Show>
  );
}
