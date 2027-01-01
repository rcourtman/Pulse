import { createSignal } from 'solid-js';
import { CommandCopyButton } from '@/components/shared/Button';
import { copyToClipboard } from '@/utils/clipboard';

interface CopyCommandBlockProps {
  command: string;
  onCopy?: (command: string) => void | Promise<void>;
  containerClass?: string;
  codeClass?: string;
  buttonClass?: string;
}

const DEFAULT_CONTAINER_CLASS = 'relative group';
const DEFAULT_CODE_CLASS =
  'block rounded-md border border-border bg-page p-3 font-mono text-sm text-base-content';

export function CopyCommandBlock(props: CopyCommandBlockProps) {
  const [result, setResult] = createSignal('');
  const handleCopy = () => {
    setResult('');
    void (async () => {
      const copied = await copyToClipboard(props.command);
      setResult(copied ? 'Copied.' : 'Could not copy. Select the text and copy it.');
      if (!copied) return;
      await props.onCopy?.(props.command);
    })();
  };

  return (
    <div class={props.containerClass ?? DEFAULT_CONTAINER_CLASS}>
      <code class={props.codeClass ?? DEFAULT_CODE_CLASS}>{props.command}</code>
      <CommandCopyButton
        onClick={handleCopy}
        class={props.buttonClass}
        title="Copy to clipboard"
        label="Copy to clipboard"
      />
      <span class="sr-only" role="status">
        {result()}
      </span>
    </div>
  );
}

export default CopyCommandBlock;
