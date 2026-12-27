import type { JSX } from 'solid-js';
import { Show } from 'solid-js';
import { formHelpText } from './Form';
import { HelpIcon } from './HelpIcon';

interface HelpNoteProps {
  /** The one line shown on the page. It holds anything people need before they choose. */
  children: JSX.Element;
  /** Names the subject in the help window, such as the field's label. */
  title: string;
  /** The rest of the explanation, behind the question mark. */
  more: JSX.Element;
  docUrl?: string;
  /** Lets a control point at the note. `helpNoteDescribedBy(id)` also reads out the longer text. */
  id?: string;
  class?: string;
}

export const helpNoteDescribedBy = (id: string) => `${id} ${id}-more`;

/**
 * Help beside a setting: a short line, with the longer explanation behind a
 * question mark. Warnings about security, data loss or cost go in the line.
 */
export function HelpNote(props: HelpNoteProps) {
  return (
    <>
      <p id={props.id} class={props.class ?? formHelpText}>
        {props.children}{' '}
        {/* The negative margin keeps the touch target from stretching the line. */}
        <HelpIcon
          class="-my-4 -ml-3 align-middle sm:-my-2 sm:-ml-1.5"
          inline={{ title: props.title, description: props.more, docUrl: props.docUrl }}
        />
      </p>
      <Show when={props.id}>
        <div id={`${props.id}-more`} hidden>
          {props.more}
        </div>
      </Show>
    </>
  );
}

export default HelpNote;
