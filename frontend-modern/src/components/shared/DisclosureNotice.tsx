import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { splitProps, type ComponentProps, type JSX } from 'solid-js';
import { InlineNotice } from './InlineNotice';

type DisclosureNoticeProps = Omit<ComponentProps<typeof InlineNotice>, 'children'> & {
  /** What is wrong, in one short line. It has to make sense without being opened. */
  headline: JSX.Element;
  /** What it means, which things are affected and what to do about it. */
  children: JSX.Element;
};

/**
 * A page notice that is one line until it is opened. The explanation stays in
 * the document while closed, so browser find-in-page still reaches it. A notice
 * whose text people need before they act belongs in a plain InlineNotice.
 */
export function DisclosureNotice(props: DisclosureNoticeProps) {
  const [local, rest] = splitProps(props, ['headline', 'children']);
  return (
    <InlineNotice {...rest}>
      <details class="group">
        <summary class="flex min-h-11 cursor-pointer list-none items-center gap-1.5 rounded-sm font-semibold focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current sm:min-h-6 [&::-webkit-details-marker]:hidden">
          <span class="min-w-0 wrap-anywhere">{local.headline}</span>
          <ChevronRightIcon
            class="h-4 w-4 shrink-0 transition-transform group-open:rotate-90"
            aria-hidden="true"
          />
        </summary>
        <div class="pt-1 text-xs leading-5"> {local.children}</div>
      </details>
    </InlineNotice>
  );
}

export default DisclosureNotice;
