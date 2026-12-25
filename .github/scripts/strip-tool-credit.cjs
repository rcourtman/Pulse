'use strict';

// Coding tools sign the descriptions and comments they write. Pulse discloses
// how it is developed in docs/AI_TRANSPARENCY.md, so those signatures are
// removed from text the maintainer or the maintainer's bot posts. Text written
// by anyone else is never changed.
const OWN_AUTHORS = new Set(['rcourtman', 'pulse-triage[bot]']);

const PRIVATE_LINK = String.raw`https:\/\/claude\.ai\/code\/(?:project|session)[^\s)]*`;
const CREDIT_LINES = [
  /^[_*]*(?:🤖\s*)?Generated (?:by|with) \[?Claude(?: Code)?\]?(?:\(https:\/\/claude\.(?:ai|com)\/[^\s)]*\))?[_*.]*$/iu,
  new RegExp(String.raw`^[_*]*Requested by\b.*\(${PRIVATE_LINK}\)[_*]*$`, 'iu'),
  /^Co-authored-by:\s.*(?:\bClaude\b|@anthropic\.com).*$/iu,
  /^Claude-Session:\s.*$/iu,
  new RegExp(String.raw`^<?${PRIVATE_LINK}>?$`, 'iu'),
];
const INLINE_LINK = new RegExp(String.raw`\[([^\]\n]*)\]\(${PRIVATE_LINK}\)`, 'giu');
const FENCE = /^ {0,3}(`{3,}|~{3,})/;

function stripToolCredit(body) {
  if (typeof body !== 'string' || body === '') return body;
  const newline = body.includes('\r\n') ? '\r\n' : '\n';
  const kept = [];
  let fence = null;
  let changed = false;
  let footerStart = -1;

  for (const line of body.split(/\r?\n/)) {
    const marker = FENCE.exec(line)?.[1];
    if (fence) {
      if (marker && marker[0] === fence[0] && marker.length >= fence.length) fence = null;
      kept.push(line);
      continue;
    }
    if (marker) {
      fence = marker;
      kept.push(line);
      continue;
    }
    if (CREDIT_LINES.some((pattern) => pattern.test(line.trim()))) {
      changed = true;
      // Joining the text around a removed line must not double its blank line.
      if (kept.length > 0 && kept.at(-1).trim() === '') kept.pop();
      footerStart = kept.length;
      continue;
    }
    const unlinked = line.replace(INLINE_LINK, '$1');
    if (unlinked !== line) changed = true;
    kept.push(unlinked);
  }
  if (!changed) return body;

  const trimEnd = () => {
    while (kept.length > 0 && kept.at(-1).trim() === '') kept.pop();
  };
  trimEnd();
  // A rule that only introduced the removed footer has nothing left to divide.
  if (footerStart >= kept.length && kept.at(-1)?.trim() === '---') {
    kept.pop();
    trimEnd();
  }
  return kept.join(newline);
}

function targetFor(context) {
  const { owner, repo } = context.repo;
  const { comment, review, issue, pull_request: pullRequest } = context.payload;
  const base = { owner, repo };
  switch (context.eventName) {
    case 'issue_comment':
      return {
        params: { ...base, comment_id: comment.id },
        get: 'GET /repos/{owner}/{repo}/issues/comments/{comment_id}',
        update: 'PATCH /repos/{owner}/{repo}/issues/comments/{comment_id}',
      };
    case 'pull_request_review_comment':
      return {
        params: { ...base, comment_id: comment.id },
        get: 'GET /repos/{owner}/{repo}/pulls/comments/{comment_id}',
        update: 'PATCH /repos/{owner}/{repo}/pulls/comments/{comment_id}',
      };
    case 'pull_request_review':
      return {
        params: { ...base, pull_number: pullRequest.number, review_id: review.id },
        get: 'GET /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}',
        update: 'PUT /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}',
      };
    case 'issues':
    case 'pull_request':
      return {
        params: { ...base, issue_number: (issue ?? pullRequest).number },
        get: 'GET /repos/{owner}/{repo}/issues/{issue_number}',
        update: 'PATCH /repos/{owner}/{repo}/issues/{issue_number}',
      };
    default:
      return null;
  }
}

async function cleanEvent({ github, context, core }) {
  const target = targetFor(context);
  if (!target) {
    core.setFailed(`Unsupported event ${context.eventName}.`);
    return;
  }
  // Read the live text: the event snapshot may already have been replaced.
  let data;
  try {
    ({ data } = await github.request(target.get, target.params));
  } catch (error) {
    // Comments are often deleted while this job waits for a runner.
    if (error.status !== 404 || !context.payload.comment) throw error;
    core.info('The comment has been deleted; nothing to clean.');
    return;
  }
  if (!OWN_AUTHORS.has(data.user?.login)) {
    core.info('Written by someone else; leaving it alone.');
    return;
  }
  const cleaned = stripToolCredit(data.body);
  if (cleaned === data.body) {
    core.info('No tool credit found.');
    return;
  }
  if (!cleaned && context.eventName !== 'issues' && context.eventName !== 'pull_request') {
    core.warning('The comment holds nothing but tool credit; leaving it alone.');
    return;
  }
  await github.request(target.update, { ...target.params, body: cleaned });
  core.info('Removed tool credit.');
}

module.exports = { cleanEvent, stripToolCredit };
