import { createMemo, createSignal } from 'solid-js';
import {
  canAddTag,
  getNextTagsAfterAdd,
  getNextTagsAfterBackspace,
  getNextTagsAfterRemove,
  isTagInputCommitKey,
  normalizeTagInputValue,
  TAG_INPUT_CONTAINER_CLASS,
} from '@/components/shared/tagInputModel';

export interface TagInputProps {
  tags: string[];
  onChange: (tags: string[]) => void;
  label: string;
  placeholder?: string;
  class?: string;
  disabled?: boolean;
}

export function useTagInputState(props: TagInputProps) {
  const [inputValue, setInputValue] = createSignal('');
  let inputRef: HTMLInputElement | undefined;

  const commitTag = () => {
    if (props.disabled) return;
    const normalizedValue = normalizeTagInputValue(inputValue());
    if (canAddTag(props.tags, normalizedValue)) {
      props.onChange(getNextTagsAfterAdd(props.tags, normalizedValue));
    }
    setInputValue('');
  };

  const containerClass = createMemo(() =>
    `${TAG_INPUT_CONTAINER_CLASS} ${props.disabled ? 'opacity-75 bg-surface-alt/50' : ''} ${props.class ?? ''}`.trim(),
  );

  return {
    containerClass,
    handleBlur: () => {
      if (props.disabled) return;
      commitTag();
    },
    handleContainerClick: () => {
      if (props.disabled) return;
      inputRef?.focus();
    },
    handleInput: (event: InputEvent & { currentTarget: HTMLInputElement; target: Element }) => {
      if (props.disabled) return;
      setInputValue(event.currentTarget.value);
    },
    handleKeyDown: (event: KeyboardEvent) => {
      if (props.disabled) return;
      if (isTagInputCommitKey(event.key)) {
        event.preventDefault();
        commitTag();
        return;
      }

      if (event.key === 'Backspace' && !inputValue() && props.tags.length > 0) {
        props.onChange(getNextTagsAfterBackspace(props.tags));
      }
    },
    handleRemoveTag: (event: MouseEvent, indexToRemove: number) => {
      event.stopPropagation();
      if (props.disabled) return;
      props.onChange(getNextTagsAfterRemove(props.tags, indexToRemove));
      // A keyboard press removes the focused button with its tag. Keep focus in
      // the field. A tap or click must not open the phone keyboard.
      if (event.detail === 0) inputRef?.focus();
    },
    inputValue,
    setInputRef: (element: HTMLInputElement) => {
      inputRef = element;
    },
  };
}
