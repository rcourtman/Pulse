import { A, useNavigate } from '@solidjs/router';
import { Show, createMemo, createSignal } from 'solid-js';
import { NOTIFICATION_SETUP_PATH } from '@/features/alerts/notificationSetup/notificationSetupModel';
import { Button } from '@/components/shared/Button';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { showError } from '@/utils/toast';
import { answerAddition, nextAddition, type Addition } from './additionOffers';
import { PAGE_WORDS, setPageAdded } from './optionalPages';

const NOTIFICATIONS = {
  name: 'Get told when something breaks',
  does: 'Pulse can send you a message by email, phone or chat.',
  route: NOTIFICATION_SETUP_PATH,
};

const wordsFor = (addition: Addition) =>
  addition === 'notifications' ? NOTIFICATIONS : PAGE_WORDS[addition];

/** Offers a new install one extra at a time, on the page about its systems. */
export function NextAddition() {
  const navigate = useNavigate();
  const now = useRelativeTimeNow();
  const [saving, setSaving] = createSignal(false);
  const offer = createMemo(() => nextAddition(now()));

  const add = async (addition: Addition) => {
    if (addition === 'notifications') return;
    setSaving(true);
    try {
      await setPageAdded(addition, true);
      answerAddition(addition);
      navigate(PAGE_WORDS[addition].route);
    } catch {
      showError(`Could not add ${PAGE_WORDS[addition].name}. Try again.`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Show when={offer()} keyed>
      {(addition) => {
        const { name, does, route } = wordsFor(addition);
        return (
          <aside
            aria-label="Something you can add"
            data-testid="next-addition"
            class="mb-3 flex flex-col gap-2 rounded-md border border-border bg-surface px-3 py-2 sm:flex-row sm:items-center sm:gap-4"
          >
            <p class="min-w-0 flex-1 text-sm text-muted">
              <span class="font-medium text-base-content">{name}.</span> {does}
            </p>
            <div class="flex shrink-0 items-center gap-2">
              <Show
                when={addition === 'notifications'}
                fallback={
                  <Button
                    variant="primary"
                    size="sm"
                    class="min-h-11 sm:min-h-8"
                    aria-label={`Add ${name}`}
                    isLoading={saving()}
                    onClick={() => void add(addition)}
                  >
                    Add
                  </Button>
                }
              >
                <A
                  href={route}
                  class="inline-flex min-h-11 items-center rounded-md bg-blue-600 px-3 text-sm font-medium text-white hover:bg-blue-700 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:min-h-8"
                >
                  Set up
                </A>
              </Show>
              <Button
                variant="ghost"
                size="sm"
                class="min-h-11 sm:min-h-8"
                aria-label={`Not now: ${name}`}
                title="Settings, General keeps the list"
                disabled={saving()}
                onClick={() => answerAddition(addition)}
              >
                Not now
              </Button>
            </div>
          </aside>
        );
      }}
    </Show>
  );
}
