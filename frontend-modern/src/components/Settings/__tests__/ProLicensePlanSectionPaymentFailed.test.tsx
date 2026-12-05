import { describe, expect, it, afterEach } from 'vitest';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import type { Component } from 'solid-js';
import { ProLicensePlanSection } from '../ProLicensePlanSection';
import { SELF_HOSTED_PRO_BILLING_PRESENTATION } from '../selfHostedBillingPresentation';
import { PULSE_PRO_MANAGE_BILLING_URL } from '@/utils/licensePresentation';
import { resolveUpgradeDestination } from '@/utils/upgradeNavigation';

const GRACE_END = '2099-12-12T09:00:00Z';

const baseProps = () => ({
  activationSuccessSummary: null,
  commercialMigrationNotice: null,
  commercialPlanModel: { summary: [], details: [] },
  currentPlanSummary: {
    title: 'Pulse Pro',
    body: 'Paid features are on',
    badgeClass: '',
    statusLabel: 'Grace Period',
    unlockedFeaturesLabel: 'Included',
    unlockedFeatures: [],
    includedExtras: [],
    supplementalBadges: [],
  },
  grandfatheredPriceNotice: null,
  hasLicenseDetails: true,
  loading: false,
  onReload: () => {},
  planComparisonSummary: {
    cards: [],
    action: {
      label: SELF_HOSTED_PRO_BILLING_PRESENTATION.planComparisonActionLabel,
      destination: resolveUpgradeDestination(
        '/auth/license-purchase-start?feature=self_hosted_plan',
      ),
    },
  },
  planSelectionPrompt: null,
  planStatus: null,
  purchaseActivationNotice: null,
  purchaseActivationAction: null,
});

const renderInRouter = (component: Component) => {
  render(() => (
    <Router>
      <Route path="/" component={component} />
    </Router>
  ));
};

describe('ProLicensePlanSection grace period', () => {
  afterEach(() => cleanup());

  it('says the payment failed and links to the card update page', () => {
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseProps()}
        entitlements={{
          in_grace_period: true,
          grace_period_end: GRACE_END,
          payment_failed: true,
        }}
      />
    ));

    expect(screen.getByText(/Last payment failed\. Pro stays on until .*2099\./)).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Update your card' });
    expect(link.getAttribute('href')).toBe(PULSE_PRO_MANAGE_BILLING_URL);
    expect(link.getAttribute('target')).toBe('_blank');
  });

  it('keeps the plain grace line when no payment failed', () => {
    renderInRouter(() => (
      <ProLicensePlanSection
        {...baseProps()}
        entitlements={{ in_grace_period: true, grace_period_end: GRACE_END }}
      />
    ));

    expect(screen.getByText(/Grace until/)).toBeTruthy();
    expect(screen.queryByText(/payment failed/i)).toBeNull();
    expect(screen.queryByRole('link', { name: 'Update your card' })).toBeNull();
  });
});
