import { cleanup, renderHook } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useThresholdSliderState } from '@/components/Workloads/useThresholdSliderState';
import { temperatureStore } from '@/utils/temperature';

describe('useThresholdSliderState', () => {
  afterEach(() => {
    temperatureStore.setUnit('celsius');
    cleanup();
  });

  it('centralizes threshold slider derivations, Fahrenheit conversion, and drag cleanup', () => {
    const onChange = vi.fn();
    const scrollToSpy = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const addWindowSpy = vi.spyOn(window, 'addEventListener');
    const removeWindowSpy = vi.spyOn(window, 'removeEventListener');
    const addDocumentSpy = vi.spyOn(document, 'addEventListener');
    const removeDocumentSpy = vi.spyOn(document, 'removeEventListener');

    const { result } = renderHook(() =>
      useThresholdSliderState({
        value: 80,
        onChange,
        type: 'temperature',
      }),
    );

    expect(result.thumbPosition()).toBe(80);
    expect(result.thumbTransform()).toBe('translateY(-50%) translateX(-50%)');
    expect(result.sliderLabel()).toBe('80°C');
    expect(result.sliderTitle()).toBe('Temperature: 80°C');
    expect(result.isDragging()).toBe(false);

    temperatureStore.setUnit('fahrenheit');
    expect(result.sliderLabel()).toBe('176°F');
    expect(result.sliderTitle()).toBe('Temperature: 176°F');

    result.handleInput({
      currentTarget: { value: '75' },
    } as unknown as InputEvent & { currentTarget: HTMLInputElement; target: HTMLInputElement });
    expect(onChange).toHaveBeenCalledWith(75);

    result.handleMouseDown?.();
    expect(result.isDragging()).toBe(true);
    expect(addWindowSpy).toHaveBeenCalledWith('scroll', expect.any(Function), { capture: true });
    expect(addDocumentSpy).toHaveBeenCalledWith('mouseup', expect.any(Function));

    const scrollHandler = addWindowSpy.mock.calls.find((call) => call[0] === 'scroll')?.[1] as
      EventListener | undefined;
    expect(scrollHandler).toBeTypeOf('function');
    scrollHandler?.(new Event('scroll'));
    expect(scrollToSpy).toHaveBeenCalled();

    cleanup();

    expect(removeWindowSpy).toHaveBeenCalledWith('scroll', expect.any(Function), {
      capture: true,
    });
    expect(removeDocumentSpy).toHaveBeenCalledWith('mouseup', expect.any(Function));
  });
});
