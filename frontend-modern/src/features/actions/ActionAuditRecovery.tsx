import { focusIfLost } from '@/utils/focusIfLost';
import { Show, type Accessor, type Component } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { FormTextarea } from '@/components/shared/FormTextarea';

const ActionAuditRecovery: Component<{
  recoveryOpen: Accessor<boolean>;
  setRecoveryOpen: (open: boolean) => void;
  recoveryReason: Accessor<string>;
  setRecoveryReason: (reason: string) => void;
  recoveryConfirmed: Accessor<boolean>;
  setRecoveryConfirmed: (confirmed: boolean) => void;
  busy: Accessor<boolean>;
  closeStuckAudit: () => Promise<void>;
}> = (props) => (
  <section
    aria-labelledby="action-stuck-recovery-heading"
    data-testid="action-stuck-recovery"
    class="mt-4 rounded-lg border border-amber-300 bg-amber-50 p-4 text-sm dark:bg-amber-950/40"
  >
    <h3 id="action-stuck-recovery-heading" class="font-semibold">
      Receipt still missing
    </h3>
    <p class="mt-2">
      Pulse sent this action but cannot confirm what the agent did. Check the actual resource
      directly before any retry. For a container update, check the running container and image, not
      just this audit record.
    </p>
    <Show
      when={props.recoveryOpen()}
      fallback={
        <Button
          variant="secondary"
          size="sm"
          class="mt-3"
          onClick={(event) => {
            const section = event.currentTarget.closest('section');
            props.setRecoveryOpen(true);
            focusIfLost(() => section?.querySelector('textarea'));
          }}
        >
          Close stuck audit record…
        </Button>
      }
    >
      <div class="mt-4 space-y-3 border-t border-amber-300 pt-4 dark:border-amber-800">
        <p>
          This only closes the Pulse audit with an <strong>inconclusive</strong> outcome. It does
          not cancel the agent operation, roll back the change, or prove that the operation failed.
        </p>
        <FormTextarea
          label="What did you verify directly?"
          help="Record the resource state you checked and why the receipt cannot be recovered. This becomes part of the audit."
          value={props.recoveryReason()}
          onInput={(event) => props.setRecoveryReason(event.currentTarget.value)}
          maxLength={500}
          rows={3}
        />
        <label class="flex cursor-pointer items-start gap-2">
          <input
            type="checkbox"
            class="mt-1 h-4 w-4"
            checked={props.recoveryConfirmed()}
            onChange={(event) => props.setRecoveryConfirmed(event.currentTarget.checked)}
          />
          <span>
            I checked the actual resource and understand the operation outcome remains unknown.
          </span>
        </label>
        <div class="flex flex-wrap gap-2">
          <Button
            variant="danger"
            size="sm"
            disabled={
              props.busy() ||
              !props.recoveryConfirmed() ||
              props.recoveryReason().trim().length < 15
            }
            onClick={() => void props.closeStuckAudit()}
          >
            Close audit as inconclusive
          </Button>
          <Button
            size="sm"
            disabled={props.busy()}
            onClick={(event) => {
              const section = event.currentTarget.closest('section');
              props.setRecoveryOpen(false);
              focusIfLost(() => section?.querySelector('button'));
            }}
          >
            Keep waiting
          </Button>
        </div>
      </div>
    </Show>
  </section>
);

export default ActionAuditRecovery;
