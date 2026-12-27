const test = require('node:test');
const assert = require('node:assert/strict');
const { checkReadback } = require('../browser.cjs');

const login = 'Check the login, token and permissions for this destination.';
const certificate = 'Check that the certificate is trusted, current and matches the server name.';

function verify(...attempts) {
  const rows = attempts.map(([cause, text, insideDetails]) =>
    ['Not retried', 'Email', cause, insideDetails ? '' : text, 'Open settings'].join('\n'),
  );
  const steps = attempts.map(([, text, insideDetails]) => ({ text, insideDetails }));
  checkReadback('problems', rows, steps, 'causes', 'actions');
}

test('only a repeated correction may move into the details of a later attempt', () => {
  const first = ['Authentication failure', login, false];
  const repeated = ['Authentication failure', login, true];
  verify(first, repeated, repeated, ['TLS failure', certificate, false]);
  assert.throws(() => verify(repeated), /only identical adjacent advice/);
  assert.throws(() => verify(first, first), /only identical adjacent advice/);
  assert.throws(
    () => verify(first, ['TLS failure', certificate, true]),
    /only identical adjacent advice/,
  );
  assert.throws(
    () => verify(first, ['TLS failure', login, true]),
    /advice does not address the cause/,
  );
});

test('a repaired delivery must not keep a stale correction', () => {
  const repaired = 'Sent later\nEmail\nAuthentication failure';
  checkReadback('problems', [repaired], [null], 'repaired', 'actions');
  assert.throws(
    () => checkReadback('problems', [repaired + '\nOpen settings'], [null], 'repaired', 'actions'),
    /stale correction/,
  );
});
