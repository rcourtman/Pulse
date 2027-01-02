import { Index, Show, type Component } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { controlClass } from '@/components/shared/Form';
import {
  aiRequestHeadersNeedReentry,
  isAIRequestHeaderValueSaved,
  type AIRequestHeaderForm,
} from '@/components/Settings/aiSettingsModel';

interface AIRequestHeadersProps {
  provider: string;
  headers: AIRequestHeaderForm[];
  url: string;
  savedUrl: string;
  disabled: boolean;
  onChange: (headers: AIRequestHeaderForm[]) => void;
}

/** Extra request headers for a custom endpoint, closed until someone needs them. */
export const AIRequestHeaders: Component<AIRequestHeadersProps> = (props) => {
  const update = (index: number, patch: Partial<AIRequestHeaderForm>) =>
    props.onChange(
      props.headers.map((header, position) =>
        position === index ? { ...header, ...patch } : { ...header },
      ),
    );
  const needsReentry = () => aiRequestHeadersNeedReentry(props.headers, props.savedUrl, props.url);

  return (
    <div class="space-y-1">
      <details>
        <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 text-xs text-muted hover:text-base-content focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-1">
          Request headers
          <Show when={props.headers.length > 0}> ({props.headers.length})</Show>
        </summary>
        <div class="space-y-2 pt-1">
          <p class="text-xs text-muted">
            Sent with every request to this address, for gateways that need them. Saved values are
            never shown again.
          </p>
          {/* By position: typing replaces the header object, and a keyed list
              would rebuild the field being typed in. */}
          <Index each={props.headers}>
            {(header, index) => (
              <div class="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
                <input
                  type="text"
                  value={header().name}
                  onInput={(event) => update(index, { name: event.currentTarget.value })}
                  placeholder="Header name"
                  aria-label={`${props.provider} request header ${index + 1} name`}
                  autocomplete="off"
                  class={controlClass()}
                  disabled={props.disabled}
                />
                <input
                  type="password"
                  value={header().value}
                  onInput={(event) => update(index, { value: event.currentTarget.value })}
                  placeholder={
                    isAIRequestHeaderValueSaved(header()) && !needsReentry()
                      ? 'Saved. Leave blank to keep it'
                      : 'Header value'
                  }
                  aria-label={`${props.provider} request header ${index + 1} value`}
                  autocomplete="new-password"
                  class={controlClass()}
                  disabled={props.disabled}
                />
                <Button
                  variant="dangerOutline"
                  class="justify-self-end"
                  size="settingsAction"
                  aria-label={`Remove ${props.provider} request header ${index + 1}`}
                  onClick={() =>
                    props.onChange(props.headers.filter((_, position) => position !== index))
                  }
                  disabled={props.disabled}
                >
                  Remove
                </Button>
              </div>
            )}
          </Index>
          <Button
            variant="outline"
            size="settingsAction"
            onClick={() => props.onChange([...props.headers, { name: '', value: '' }])}
            disabled={props.disabled}
          >
            Add header
          </Button>
        </div>
      </details>
      <Show when={needsReentry()}>
        <p role="alert" class="text-xs text-red-600 dark:text-red-400">
          Server changed. Enter the request header values again or remove the headers.
        </p>
      </Show>
    </div>
  );
};
