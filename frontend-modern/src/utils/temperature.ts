import { createSignal, createRoot } from 'solid-js';
import {
  getDefaultDisplayMetricThresholds,
  type DisplayMetricType,
  type MetricDisplayThresholds,
} from './metricThresholds';
import { STORAGE_KEYS } from './localStorage';

type TemperatureUnit = 'celsius' | 'fahrenheit';

// Reactive temperature unit store - created once and shared across the app
const createTemperatureStore = () => {
  // Load initial value from localStorage
  const stored = localStorage.getItem(STORAGE_KEYS.TEMPERATURE_UNIT);
  const initial: TemperatureUnit = stored === 'fahrenheit' ? 'fahrenheit' : 'celsius';

  const [unit, setUnitInternal] = createSignal<TemperatureUnit>(initial);

  const setUnit = (newUnit: TemperatureUnit) => {
    localStorage.setItem(STORAGE_KEYS.TEMPERATURE_UNIT, newUnit);
    setUnitInternal(newUnit);
  };

  return { unit, setUnit };
};

// Create the store at module level using createRoot to avoid context issues
export const temperatureStore = createRoot(createTemperatureStore);

/**
 * Convert Celsius to Fahrenheit
 */
export const celsiusToFahrenheit = (celsius: number): number => {
  return (celsius * 9) / 5 + 32;
};

/**
 * Convert Fahrenheit to Celsius
 */
export const fahrenheitToCelsius = (fahrenheit: number): number => {
  return ((fahrenheit - 32) * 5) / 9;
};

/**
 * Format a temperature value with the appropriate unit symbol.
 * Uses the global temperature unit preference.
 * @param celsius - Temperature in Celsius
 * @param options - Formatting options
 * @returns Formatted temperature string (e.g., "72°C" or "162°F")
 */
export const formatTemperature = (
  celsius: number | null | undefined,
  options: { showUnit?: boolean; decimals?: number } = {},
): string => {
  const { showUnit = true, decimals = 0 } = options;

  if (celsius === null || celsius === undefined || !Number.isFinite(celsius)) {
    return '—';
  }

  const unit = temperatureStore.unit();
  const value = unit === 'fahrenheit' ? celsiusToFahrenheit(celsius) : celsius;
  const symbol = unit === 'fahrenheit' ? '°F' : '°C';

  const formatted = decimals > 0 ? value.toFixed(decimals) : Math.round(value).toString();

  return showUnit ? `${formatted}${symbol}` : formatted;
};

/**
 * Get the current temperature unit symbol
 */
export const getTemperatureSymbol = (): string => {
  return temperatureStore.unit() === 'fahrenheit' ? '°F' : '°C';
};

const TEMPERATURE_TEXT_CLASSES = {
  critical: 'text-red-700 dark:text-red-300',
  warning: 'text-amber-700 dark:text-amber-300',
  normal: 'text-green-700 dark:text-green-300',
} as const;

export type TemperatureAlertTone = 'danger' | 'warning';

export const TEMPERATURE_ALERT_TONE_CLASSES: Record<TemperatureAlertTone, string> = {
  danger: TEMPERATURE_TEXT_CLASSES.critical,
  warning: TEMPERATURE_TEXT_CLASSES.warning,
};

/**
 * Alert tone for a temperature reading inside key-value detail drawers where
 * normal readings stay neutral. Returns null when neither an active threshold
 * nor an open unacknowledged alert marks the reading as warning or critical.
 */
export const getTemperatureAlertTone = (
  celsius: number | null | undefined,
  thresholds?: MetricDisplayThresholds | null,
  openAlertSeverity?: 'warning' | 'critical' | null,
): TemperatureAlertTone | null => {
  if (celsius === null || celsius === undefined || !Number.isFinite(celsius)) return null;
  if (openAlertSeverity === 'critical') return 'danger';
  if (thresholds && thresholds.critical > 0) {
    if (celsius >= thresholds.critical) return 'danger';
    if (celsius >= thresholds.warning) return 'warning';
  }
  return openAlertSeverity === 'warning' ? 'warning' : null;
};

export type TemperatureDisplayMetric = Extract<
  DisplayMetricType,
  'temperature' | 'diskTemperature'
>;

/**
 * Colour for a temperature reading. An open alert on the reading sets a floor:
 * the alert holds until the reading falls to its clear level, so a reading
 * that has dipped under the trigger must not look healthy beside the alert.
 */
export const getTemperatureTextClass = (
  celsius: number | null | undefined,
  thresholds?: MetricDisplayThresholds | null,
  metric: TemperatureDisplayMetric = 'temperature',
  openAlertSeverity?: 'warning' | 'critical' | null,
): string => {
  if (celsius === null || celsius === undefined || !Number.isFinite(celsius)) return 'text-muted';
  // Null disk thresholds mean disk temperature alerting is off for that disk.
  if (metric === 'diskTemperature' && thresholds === null && !openAlertSeverity) {
    return 'text-base-content';
  }
  const effective =
    thresholds ??
    (metric === 'diskTemperature' && thresholds === null
      ? null
      : getDefaultDisplayMetricThresholds(metric));
  const tone = getTemperatureAlertTone(celsius, effective, openAlertSeverity);
  return tone ? TEMPERATURE_ALERT_TONE_CLASSES[tone] : TEMPERATURE_TEXT_CLASSES.normal;
};
