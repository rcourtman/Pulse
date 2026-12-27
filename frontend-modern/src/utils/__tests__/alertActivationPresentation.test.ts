import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import {
  getAlertActivationFailure,
  getAlertActivationPresentation,
  getAlertActivationSuccess,
  getAlertDeactivationFailure,
  getAlertDeactivationSuccess,
} from '@/utils/alertActivationPresentation';

describe('getAlertActivationPresentation', () => {
  beforeEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
  });

  afterEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('returns the enabled notification presentation', () => {
    expect(getAlertActivationPresentation({ isActive: true })).toEqual({
      label: 'Send notifications',
      trackClass: 'relative h-6 w-11 rounded-full transition bg-blue-600',
      thumbClass:
        'absolute top-[2px] left-[2px] h-5 w-5 rounded-full bg-white shadow-sm transition-all translate-x-5',
    });
  });

  it('returns the paused busy notification presentation', () => {
    expect(getAlertActivationPresentation({ isActive: false, isBusy: true })).toEqual({
      label: 'Send notifications',
      trackClass: 'relative h-6 w-11 rounded-full transition bg-surface-hover opacity-50',
      thumbClass:
        'absolute top-[2px] left-[2px] h-5 w-5 rounded-full bg-white shadow-sm transition-all translate-x-0',
    });
  });

  it('returns canonical activation feedback copy', () => {
    expect(getAlertActivationSuccess()).toBe(
      "Notifications enabled. You'll now receive notifications when issues are detected.",
    );
    expect(getAlertActivationFailure()).toBe('Unable to enable notifications. Please try again.');
    expect(getAlertDeactivationSuccess()).toBe(
      'Notifications paused. Pulse will keep detecting and showing active alerts.',
    );
    expect(getAlertDeactivationFailure()).toBe('Unable to pause notifications. Please try again.');
  });

  it('localizes activation labels and feedback through the active locale', () => {
    setActiveLocale('es');

    expect(getAlertActivationPresentation({ isActive: true }).label).toBe('Enviar notificaciones');
    expect(getAlertActivationPresentation({ isActive: false }).label).toBe('Enviar notificaciones');
    expect(getAlertActivationSuccess()).toBe(
      'Notificaciones activadas. Ahora recibirás avisos cuando se detecten problemas.',
    );
    expect(getAlertActivationFailure()).toBe(
      'No se pudieron activar las notificaciones. Inténtalo de nuevo.',
    );
    expect(getAlertDeactivationSuccess()).toBe(
      'Notificaciones pausadas. Pulse seguirá detectando y mostrando alertas activas.',
    );
    expect(getAlertDeactivationFailure()).toBe(
      'No se pudieron pausar las notificaciones. Inténtalo de nuevo.',
    );
  });
});
