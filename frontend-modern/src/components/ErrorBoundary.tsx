import { Component, JSX, ErrorBoundary as SolidErrorBoundary, Show } from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';

import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { logError } from '@/utils/logger';
import { SectionHeader } from '@/components/shared/SectionHeader';

interface ErrorBoundaryProps {
  children: JSX.Element;
  fallback?: (error: Error, reset: () => void) => JSX.Element;
  onError?: (error: Error) => void;
}

const DefaultErrorFallback: Component<{ error: Error; reset: () => void }> = (props) => {
  return (
    <div class="min-h-screen flex items-center justify-center p-4">
      <div class="max-w-md w-full bg-surface rounded-md shadow-xs p-6">
        <div class="flex items-center mb-4">
          <AlertTriangleIcon class="mr-3 h-12 w-12 text-red-500" aria-hidden="true" />
          <div>
            <SectionHeader
              title="Pulse couldn't show this page"
              description="An unexpected error stopped it from displaying"
              size="md"
              titleClass="text-base-content"
              descriptionClass="text-sm text-muted"
            />
          </div>
        </div>

        <CalloutCard
          tone="danger"
          scale="compact"
          padding="sm"
          class="mb-4"
          description="Try again, or reload the page."
        />

        <div class="flex gap-2">
          <Button onClick={props.reset} variant="primary" size="md" class="flex-1">
            Try Again
          </Button>
          <Button
            onClick={() => window.location.reload()}
            variant="secondary"
            size="md"
            class="flex-1"
          >
            Reload Page
          </Button>
        </div>

        <div class="mt-4 text-xs text-muted leading-relaxed">
          If it keeps happening, include the error from your browser's developer console when you
          report it.
        </div>
      </div>
    </div>
  );
};

export const ErrorBoundary: Component<ErrorBoundaryProps> = (props) => {
  return (
    <SolidErrorBoundary
      fallback={(error, reset) => {
        // Log the error
        logError('Error boundary caught error', error);

        // Call custom error handler if provided
        if (props.onError) {
          props.onError(error);
        }

        // Render custom or default fallback
        if (props.fallback) {
          return props.fallback(error, reset);
        }

        return <DefaultErrorFallback error={error} reset={reset} />;
      }}
    >
      {props.children}
    </SolidErrorBoundary>
  );
};

// A tab left open across a Pulse update still asks for the old build's page
// files, which are gone. Each browser words the failed import differently.
const isPageDownloadError = (error: unknown): boolean =>
  error instanceof Error &&
  /dynamically imported module|importing a module script failed|unable to preload css/i.test(
    error.message,
  );

// Route-level error boundary — keeps the app shell (sidebar, header, nav) intact
// when a page component crashes. Renders inline within the content area.
export const RouteErrorBoundary: Component<{ children: JSX.Element }> = (props) => {
  return (
    <ErrorBoundary
      fallback={(error, reset) => (
        <div class="flex min-h-[60vh] items-center justify-center p-4">
          <div class="max-w-md w-full bg-surface rounded-md shadow-xs p-6">
            <div class="flex items-center mb-4">
              <AlertTriangleIcon class="mr-3 h-10 w-10 text-red-500" aria-hidden="true" />
              <SectionHeader
                title="This page couldn't load"
                headingLevel={1}
                description={
                  isPageDownloadError(error)
                    ? 'Pulse could not download it'
                    : 'An unexpected error stopped it from displaying'
                }
                size="md"
                titleClass="text-base-content"
                descriptionClass="text-sm text-muted"
              />
            </div>
            <CalloutCard
              tone="danger"
              scale="compact"
              padding="sm"
              class="mb-4"
              description={
                isPageDownloadError(error)
                  ? 'Check that Pulse is running, then try again. If Pulse was just updated, reload the page.'
                  : 'Try again, or open another page.'
              }
            />
            <div class="flex gap-2">
              <Button onClick={reset} variant="primary" size="md" class="flex-1">
                Try Again
              </Button>
              <Show when={isPageDownloadError(error)}>
                <Button
                  onClick={() => window.location.reload()}
                  variant="secondary"
                  size="md"
                  class="flex-1"
                >
                  Reload Page
                </Button>
              </Show>
            </div>
          </div>
        </div>
      )}
    >
      {props.children}
    </ErrorBoundary>
  );
};

// Component-specific error boundary with more context
export const ComponentErrorBoundary: Component<{
  name: string;
  children: JSX.Element;
}> = (props) => {
  return (
    <ErrorBoundary
      fallback={(_error, reset) => (
        <CalloutCard
          tone="danger"
          scale="compact"
          padding="md"
          icon={<AlertTriangleIcon class="h-5 w-5" aria-hidden="true" />}
          title="This part of the page couldn't be shown"
          description="Retry, or reload the page. The error is in your browser's developer console."
        >
          <Button onClick={reset} variant="danger" size="xs" class="mt-1">
            Retry
          </Button>
        </CalloutCard>
      )}
      onError={(error) => {
        logError(`Error in component ${props.name}`, error);
      }}
    >
      {props.children}
    </ErrorBoundary>
  );
};
