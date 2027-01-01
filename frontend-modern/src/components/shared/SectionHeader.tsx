import { JSX, Show, splitProps, mergeProps } from 'solid-js';
import { Dynamic } from 'solid-js/web';

type SectionHeaderProps = {
  label?: JSX.Element;
  title: JSX.Element;
  description?: JSX.Element;
  align?: 'left' | 'center';
  size?: 'sm' | 'md' | 'lg';
  headingLevel?: 1 | 2;
  titleClass?: string;
  descriptionClass?: string;
} & Omit<JSX.HTMLAttributes<HTMLDivElement>, 'title'>;

export function SectionHeader(props: SectionHeaderProps) {
  const merged = mergeProps(
    { align: 'left' as const, size: 'md' as const, titleClass: '', descriptionClass: '' },
    props,
  );
  const [local, rest] = splitProps(merged, [
    'label',
    'title',
    'description',
    'align',
    'size',
    'headingLevel',
    'titleClass',
    'descriptionClass',
    'class',
  ]);

  const alignmentClass =
    local.align === 'center' ? 'text-center items-center' : 'text-left items-start';
  const sizeClass = () => {
    switch (local.size) {
      case 'sm':
        return 'text-sm sm:text-base tracking-tight';
      case 'lg':
        return 'text-lg sm:text-xl tracking-tight';
      default:
        return 'text-base sm:text-lg tracking-tight';
    }
  };

  return (
    <div class={`flex flex-col gap-1 ${alignmentClass} ${local.class ?? ''}`.trim()} {...rest}>
      <Show when={local.label}>
        <span class="text-[0.7rem] font-semibold uppercase tracking-[0.18em] text-muted dark:text-slate-300">
          {local.label}
        </span>
      </Show>
      <Dynamic
        component={`h${local.headingLevel ?? 2}`}
        class={`${sizeClass()} font-medium text-heading ${local.titleClass ?? ''}`.trim()}
      >
        {local.title}
      </Dynamic>
      <Show when={local.description}>
        <p
          class={`text-xs sm:text-sm text-muted dark:text-slate-200 ${local.descriptionClass ?? ''}`.trim()}
        >
          {local.description}
        </p>
      </Show>
    </div>
  );
}

export default SectionHeader;
