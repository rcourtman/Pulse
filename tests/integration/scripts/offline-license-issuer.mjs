// Isolated non-release E2E issuer. No network clients or production credentials.
import { generateKeyPairSync, randomUUID, sign } from 'node:crypto';
import http from 'node:http';

const encode = value => Buffer.from(JSON.stringify(value)).toString('base64url');
export async function startOfflineLicenseIssuer() {
  const { publicKey, privateKey } = generateKeyPairSync('ed25519');
  // Each ephemeral key stands for one licence plan, as on the real server.
  const activationKey = `ppk_live_e2e_${randomUUID()}`;
  const proActivationKey = `ppk_live_e2e_${randomUUID()}`;
  const plans = new Map([
    [activationKey, { tier: 'msp', plan: 'msp_starter' }],
    [proActivationKey, { tier: 'pro', plan: 'pro_monthly' }],
  ]);
  const installations = new Map();
  const checkouts = new Map();
  const fingerprints = new Map();
  const grant = installation => {
    const now = Math.floor(Date.now() / 1000);
    const jti = `grt_${randomUUID()}`;
    const claims = { iss: 'pulse-license', aud: 'pulse-relay', sub: installation.id,
      lid: installation.license, iid: installation.id, lv: 1, st: 'active',
      tier: installation.tier, plan: installation.plan, iat: now, nbf: now, exp: now + 3600,
      jti, email: 'e2e@example.invalid' };
    const input = `${encode({ alg: 'EdDSA', typ: 'JWT' })}.${encode(claims)}`;
    return { jwt: `${input}.${sign(null, Buffer.from(input), privateKey).toString('base64url')}`,
      jti, expires_at: new Date(claims.exp * 1000).toISOString() };
  };
  const server = http.createServer(async (req, res) => {
    const reply = (status, body) => {
      res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
      res.end(JSON.stringify(body));
    };
    // Keep the real app's signed callback and its binding intact. Only the
    // external payment step is substituted by the loopback test issuer.
    const url = new URL(req.url, 'http://127.0.0.1');
    if (req.method === 'GET' && url.pathname === '/fixture/checkout-return') {
      const checkout = checkouts.get(url.searchParams.get('portal_handoff_id'));
      if (!checkout) return reply(404, { error: 'unknown fixture handoff' });
      return reply(200, { return_url: checkout.returnURL });
    }
    if (req.method === 'GET' && url.pathname === '/v1/checkout/session') {
      const checkout = [...checkouts.values()].find(item => item.session === url.searchParams.get('session_id'));
      if (!checkout) return reply(404, { error: 'unknown fixture session' });
      return reply(200, {
        status: 'fulfilled', activation_key: proActivationKey, tier: 'pro',
        purchase_return_jti: checkout.jti, portal_handoff_id: checkout.handoff,
      });
    }
    if (req.method !== 'POST' || !['/v1/activate', '/v1/grants/status', '/v1/grants/refresh', '/v1/checkout/portal-handoff'].includes(req.url)) {
      reply(404, { error: 'unsupported fixture route' }); return;
    }
    try {
      let body = '';
      for await (const chunk of req) {
        body += chunk;
        if (Buffer.byteLength(body) > 16384) { reply(413, { error: 'request too large' }); return; }
      }
      const data = JSON.parse(body);
      if (req.url === '/v1/checkout/portal-handoff') {
        const callback = new URL(data.success_url);
        if (!['127.0.0.1', 'localhost'].includes(callback.hostname) ||
            callback.pathname !== '/auth/license-purchase-activate' ||
            !callback.searchParams.get('purchase_return_token') || !data.purchase_return_jti) {
          return reply(400, { error: 'expected a local checkout return' });
        }
        if (checkouts.size >= 64) return reply(429, { error: 'fixture checkout capacity reached' });
        const handoff = 'cph_' + randomUUID();
        const session = 'cs_test_' + randomUUID();
        callback.searchParams.set('session_id', session);
        callback.searchParams.set('portal_handoff_id', handoff);
        checkouts.set(handoff, { handoff, session, jti: data.purchase_return_jti, returnURL: callback.href });
        return reply(200, { portal_handoff_id: handoff });
      }
      if (!data || typeof data.instance_fingerprint !== 'string' || !data.instance_fingerprint.trim() || data.instance_fingerprint.length > 256) {
        reply(400, { error: 'missing fixture fingerprint' }); return;
      }
      if (req.url === '/v1/activate') {
        const plan = plans.get(data.activation_key);
        if (!plan || data.runtime?.build !== 'community') {
          reply(401, { error: 'invalid fixture activation' }); return;
        }
        const binding = `${data.activation_key}\n${data.instance_fingerprint}`;
        let installation = fingerprints.get(binding);
        if (!installation) {
          if (installations.size >= 1024) { reply(429, { error: 'fixture capacity reached' }); return; }
          installation = { id: `inst_${randomUUID()}`, license: `lic_${randomUUID()}`,
            token: `pit_live_e2e_${randomUUID()}`, fingerprint: data.instance_fingerprint, ...plan };
          installations.set(installation.id, installation);
          fingerprints.set(binding, installation);
        }
        reply(201, { license: { license_id: installation.license, state: 'active', tier: installation.tier, license_version: 1 },
          installation: { installation_id: installation.id, installation_token: installation.token, status: 'active' },
          grant: grant(installation) });
        return;
      }
      const installation = installations.get(data.installation_id);
      if (!installation || req.headers.authorization !== `Bearer ${installation.token}` || data.instance_fingerprint !== installation.fingerprint) {
        reply(401, { error: 'invalid fixture installation binding' }); return;
      }
      reply(200, req.url === '/v1/grants/status'
        ? { license_version: 1, refresh_required: false, server_time: new Date().toISOString(), status_policy: { recommended_check_after_sec: 300 } }
        : { grant: grant(installation) });
    } catch { if (!res.headersSent) reply(400, { error: 'invalid fixture request' }); }
  });
  server.requestTimeout = 5000;
  server.headersTimeout = 5000;
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    publicKey: Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url').toString('base64'),
    activationKey,
    proActivationKey,
    close: () => new Promise((resolve, reject) => {
      server.close(error => error ? reject(error) : resolve());
      server.closeAllConnections();
    }),
  };
}
