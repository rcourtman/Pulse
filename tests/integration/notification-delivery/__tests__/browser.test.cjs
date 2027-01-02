const test = require('node:test');
const assert = require('node:assert/strict');
const { checkHold, checkReadback, checkRestartRows } = require('../browser.cjs');
const { checkSavedTestFeedback } = require('../operator.cjs');

const login = 'Check the login, token and permissions for this destination.';
const certificate = 'Check that the certificate is trusted, current and matches the server name.';

function verify(...attempts) {
  const rows = attempts.map(([cause, text, insideDetails]) =>
    ['Not retried', 'Email', cause, insideDetails ? '' : text, 'Open settings'].join('\n'),
  );
  const steps = attempts.map(([, text, insideDetails]) => ({ text, insideDetails }));
  checkReadback('problems', rows, steps, 'causes', 'actions');
}

test('a restart shows the retry count on the interrupted send alone', () => {
  const first = 'Sent\nLocal slack\nrestart-target (CPU)';
  const next = 'Sent\nLocal slack\nnext-target (CPU)';
  const recovery = 'Sent\nLocal slack\nResolved\nrestart-target (CPU)';
  const retry = first + '\n2 attempts';
  const interrupted = 'Sent later\nLocal slack\nrestart-target (CPU)\nPossible duplicate';
  const history = [recovery, next, retry, interrupted];
  checkRestartRows(history, 'kill', true);
  checkRestartRows(history, 'kill-accepted', true);
  checkRestartRows([recovery, next, first], 'graceful', true);
  assert.throws(() => checkRestartRows([recovery, next, retry], 'kill', true));
  assert.throws(() => checkRestartRows([recovery, next, first, interrupted], 'kill', true));
  assert.throws(() => checkRestartRows([recovery, next, retry], 'graceful', true));
  assert.throws(() => checkRestartRows([recovery, next, first, interrupted], 'graceful', true));
  assert.throws(() =>
    checkRestartRows([recovery + '\n2 attempts', next, retry, interrupted], 'kill', true),
  );
  assert.throws(() =>
    checkRestartRows([recovery, next + '\n2 attempts', retry, interrupted], 'kill', true),
  );
  for (const wrong of [
    interrupted.replace('slack', 'control'),
    interrupted.replace('restart-target', 'next-target'),
    interrupted.replace('Possible duplicate', 'Delivery unconfirmed'),
    interrupted + '\nOpen settings',
  ]) {
    assert.throws(() => checkRestartRows([recovery, next, retry, wrong], 'kill', true));
  }
});

test('the open alert must show the reason and deadline recorded by Pulse', () => {
  const quiet = { reason: 'quiet_hours:performance', quietHoursReplayAt: '2026-05-15T08:00:00Z' };
  const flap = { reason: 'flapping', suppressedUntil: '2026-05-15T09:14:30Z' };
  const visible = { width: 180, height: 18 };
  const paused = 'Flapping: notifications paused until 09:14';
  checkHold('quiet-hours', quiet, 'Quiet hours until 08:00', visible);
  checkHold('flapping', flap, paused, visible);
  assert.throws(() => checkHold('quiet-hours', quiet, paused, visible), /pause reason/);
  assert.throws(
    () => checkHold('quiet-hours', quiet, 'Quiet hours until 09:00', visible),
    /deadline/,
  );
  assert.throws(() => checkHold('flapping', flap, paused, { width: 1, height: 1 }), /hidden/);
});

test('the activity list preserves each deferred event and explains its quiet period once', () => {
  const pause = 'Held\ncycling-node\nFlapping\nCheck Alerts Overview.';
  const row = 'Deferred\ncycling-node\nQuiet hours';
  const explained = row + '\nPulse checks whether the alert is still active when quiet hours end.';
  const check = (...held) => checkReadback('activity', [pause, ...held], [], 'quiet', 'policy');
  check(explained, row, row, row);
  assert.throws(() => check(explained, row), /keep all four events/);
  assert.throws(() => check(row, row, row, row), /explain the quiet period once/);
  assert.throws(() => check(explained, explained, row, row), /explain the quiet period once/);
});

test('partial acceptance needs a recipient check, even after successful recoveries', () => {
  const action = 'Send a test email to check for refused addresses.';
  const row = 'Sent to some\nEmail\n';
  const steps = [
    { text: action, insideDetails: false },
    { text: action, insideDetails: true },
  ];
  const rows = [row + action + '\nOpen settings', row + 'Technical details\nOpen settings'];
  checkReadback('problems', rows, steps, 'partial', 'normal');
  assert.throws(
    () => verify(['Sent to some', certificate, false]),
    /advice does not address the cause/,
  );
});

test('mail advice must match the part the server refused', () => {
  const sender = 'Use a From address this mail server allows.';
  const recipient = 'Check the recipient addresses and sending permissions.';
  const message = 'Check the mail server’s size limit and content rules.';
  verify(
    ['Sender refused', sender, false],
    ['Recipient refused', recipient, false],
    ['Message refused', message, false],
  );
  assert.throws(() => verify(['Sender refused', recipient, false]), /advice does not address/);
  assert.throws(() => verify(['Recipient refused', message, false]), /advice does not address/);
  verify([
    'Recipient refused',
    'Connection lost before delivery. Check the recipient list.',
    false,
  ]);
  assert.throws(
    () => verify(['Recipient refused', 'Check for the message before retrying.', false]),
    /advice does not address/,
  );
});

test('only a repeated correction may move into the details of a later attempt', () => {
  const first = ['Authentication failure', login, false];
  const repeated = ['Authentication failure', login, true];
  verify(first, repeated, repeated, ['TLS failure', certificate, false]);
  verify(first, ['TLS failure', certificate, false], repeated);
  assert.throws(
    () => verify(first, ['TLS failure', certificate, false], first),
    /only repeated advice/,
  );
  assert.throws(() => verify(repeated), /only repeated advice/);
  assert.throws(() => verify(first, first), /only repeated advice/);
  assert.throws(() => verify(first, ['TLS failure', certificate, true]), /only repeated advice/);
  assert.throws(
    () => verify(first, ['TLS failure', login, true]),
    /advice does not address the cause/,
  );
});

test('the Overview link must land on the first fix without opening details', () => {
  const step = { text: login, insideDetails: false };
  for (const stage of ['opening-activity', 'from-overview']) {
    const review = (rows, steps) => checkReadback(stage, rows, steps, 'result', '401');
    review([login], [step]);
    assert.throws(() => review(['Sent', login], [null, step]), /first fix missing/);
    assert.throws(() => review([login], [{ ...step, insideDetails: true }]), /first fix missing/);
    assert.throws(() => review(['Authentication failure'], [step]), /first fix hidden/);
  }
});

test('a dismissed warning stays behind the notification still retrying', () => {
  const step = { text: login, insideDetails: false };
  const retry = 'Retrying\nEmail\n' + login;
  const past = 'Cancelled later\nEmail';
  for (const stage of ['opening-activity', 'from-overview', 'problems-after-dismiss']) {
    const review = (rows, steps) => checkReadback(stage, rows, steps, 'warning', 'warning');
    review([retry, past], [step, null]);
    assert.throws(() => review([past, retry], [null, step]), /remaining retry must come first/);
    assert.throws(() => review([retry], [step]), /dismissed attempt must stay/);
  }
});

test('a successful retry can repeat a message when the first reply was lost', () => {
  const inbox = 'Check the inbox before retrying.';
  const step = { text: inbox, insideDetails: false };
  const active = ['Retrying', 'Email', 'Delivery unconfirmed', inbox, 'Open settings'].join('\n');
  const past = 'Sent later\nEmail\nPossible duplicate';
  for (const scenario of ['close-before-accept', 'lost-ack']) {
    const replies = Array.from(
      { length: 8 },
      (_, i) => 'Sent later\nLocal receiver' + i + '\nPossible duplicate',
    );
    const review = (row, action) =>
      checkReadback('problems', [row, ...replies], [action], 'unconfirmed', scenario);
    review(active, step);
    review(past, null);
    assert.throws(() =>
      review(active.replace('Delivery unconfirmed', 'Rejected by destination'), step),
    );
    assert.throws(() => review(active.replace(inbox, login), { ...step, text: login }));
    assert.throws(() => review(past.replace('Possible duplicate', 'Delivery unconfirmed'), null));
    assert.throws(() => review(past + '\n' + inbox, step));
    replies[0] = replies[0].replace('Possible duplicate', 'No complete reply');
    assert.throws(() => review(past, null));
  }
});

test('a partial HTTP reply needs a check only when the receipt is missing', () => {
  const advice = 'Check for the message before retrying.';
  const check = (cause, text, third = 'Local discord') => {
    const rows = ['Local generic', 'Apprise', third].map((name, i) =>
      ['Retrying', name, cause, i === 0 ? text : '', 'Open settings'].join('\n'),
    );
    const steps = rows.map((_, i) => ({ text, insideDetails: i > 0 }));
    checkReadback('problems', rows, steps, 'unconfirmed', 'truncated');
  };
  check('No complete reply', advice);
  assert.throws(() => check('Possible duplicate', advice));
  assert.throws(
    () => check('No complete reply', advice, 'Local ntfy'),
    /without a complete receipt/,
  );
  assert.throws(() => check('Connection refused', advice));
  assert.throws(() => check('No complete reply', login), /advice does not address the cause/);
});

test('a repaired delivery must not keep a stale correction', () => {
  const repaired = 'Sent later\nEmail\nAuthentication failure';
  checkReadback('problems', [repaired], [null], 'repaired', 'actions');
  assert.throws(
    () => checkReadback('problems', [repaired + '\nOpen settings'], [null], 'repaired', 'actions'),
    /stale correction/,
  );
});

test('one saved webhook test has one persistent result', () => {
  const pass = 'Test passed\nDismiss';
  const repeated = 'Test webhook sent successfully!';
  checkSavedTestFeedback([pass], []);
  checkSavedTestFeedback([pass], ['Settings saved']);
  assert.throws(() => checkSavedTestFeedback([], [repeated]));
  assert.throws(() => checkSavedTestFeedback([pass, pass], []));
  assert.throws(() => checkSavedTestFeedback([pass + '\n' + repeated], []));
  assert.throws(() => checkSavedTestFeedback([pass], [repeated]));
});
