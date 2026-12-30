import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';
import { temperatureStore } from '@/utils/temperature';
import { PlatformTableTemperatureValue } from '../sharedPlatformPage';

afterEach(() => {
  cleanup();
  temperatureStore.setUnit('celsius');
});

describe('PlatformTableTemperatureValue', () => {
  it('uses the live preference with one decimal place', async () => {
    temperatureStore.setUnit('fahrenheit');
    render(() => <PlatformTableTemperatureValue value={37.5} />);
    expect(screen.getByText('99.5°F')).toBeInTheDocument();
    temperatureStore.setUnit('celsius');
    expect(await screen.findByText('37.5°C')).toBeInTheDocument();
  });

  it.each([null, undefined, NaN, Infinity, -Infinity, 0, -1])(
    'keeps the existing absent/sentinel reading %s unknown in either unit',
    (value) => {
      temperatureStore.setUnit('celsius');
      render(() => <PlatformTableTemperatureValue value={value} emptyText="Not reported" />);
      expect(screen.getByText('Not reported')).toBeInTheDocument();
      temperatureStore.setUnit('fahrenheit');
      expect(screen.getByText('Not reported')).toBeInTheDocument();
      expect(screen.queryByText(/°[CF]/)).not.toBeInTheDocument();
    },
  );

  it('colors live temperatures against thresholds, disabled disk alerts, and open alert floors', () => {
    render(() => (
      <div>
        <PlatformTableTemperatureValue value={60} thresholds={{ warning: 75, critical: 80 }} />
        <PlatformTableTemperatureValue value={76} thresholds={{ warning: 75, critical: 80 }} />
        <PlatformTableTemperatureValue value={82} thresholds={{ warning: 75, critical: 80 }} />
        <PlatformTableTemperatureValue
          value={72}
          thresholds={{ warning: 75, critical: 80 }}
          alertSeverity="critical"
        />
        <PlatformTableTemperatureValue value={68} thresholds={null} metric="diskTemperature" />
      </div>
    ));

    expect(screen.getByText('60.0°C')).toHaveClass('text-green-700');
    expect(screen.getByText('76.0°C')).toHaveClass('text-amber-700');
    expect(screen.getByText('82.0°C')).toHaveClass('text-red-700');
    expect(screen.getByText('72.0°C')).toHaveClass('text-red-700');
    expect(screen.getByText('68.0°C')).toHaveClass('text-base-content');
    expect(screen.getByText('68.0°C')).not.toHaveClass('text-red-700');
  });
});
