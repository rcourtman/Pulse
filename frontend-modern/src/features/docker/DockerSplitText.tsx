import { splitProps, type Component, type JSX } from 'solid-js';

/**
 * A long Docker name in a narrow cell, cut into a head that truncates and a
 * tail that stays visible, because siblings differ at the end. The tail never
 * outgrows the cell: when even it does not fit, it truncates too once the head
 * is gone. The full name stays on the title, and the two spans read as one
 * name to assistive technology. Mirrors KubernetesNameText.
 */
export const DockerSplitText: Component<
  {
    text: string;
    parts: { head: string; tail: string };
    class?: string;
    headClass?: string;
    tailProps?: JSX.HTMLAttributes<HTMLSpanElement>;
  } & Omit<JSX.HTMLAttributes<HTMLSpanElement>, 'class' | 'title' | 'onCopy' | 'children'>
> = (props) => {
  const [local, rest] = splitProps(props, ['text', 'parts', 'class', 'headClass', 'tailProps']);
  // The head and tail are flex items, so a plain copy inserts a line break
  // between them and a pasted docker command breaks. A selection inside one
  // name copies without it; wider selections copy as the browser builds them.
  const copyWithoutBreak = (event: ClipboardEvent & { currentTarget: HTMLSpanElement }) => {
    const selection = window.getSelection();
    if (!selection || selection.rangeCount === 0 || !event.clipboardData) return;
    if (!event.currentTarget.contains(selection.getRangeAt(0).commonAncestorContainer)) return;
    event.clipboardData.setData('text/plain', selection.toString().replace(/\r?\n/g, ''));
    event.preventDefault();
  };
  return (
    <span
      {...rest}
      class={`flex min-w-0 ${local.class ?? ''}`}
      title={local.text}
      onCopy={copyWithoutBreak}
    >
      <span class={`truncate ${local.headClass ?? ''}`}>{local.parts.head}</span>
      <span {...local.tailProps} class="max-w-full shrink-0 truncate text-base-content">
        {local.parts.tail}
      </span>
    </span>
  );
};

export default DockerSplitText;
