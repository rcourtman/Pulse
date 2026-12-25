const PROBES: Record<string, string> = {
  HTTP: 'Not answering over HTTP',
  ICMP: 'Not answering ping',
  TCP: 'Not accepting connections',
};

const copies = (running: number, wanted: number): string =>
  running === 0
    ? wanted === 1
      ? 'Not running'
      : `None of its ${wanted} copies are running`
    : `Only ${running} of ${wanted} copies running`;

/**
 * A problem as Summary says it. Alerts and notifications keep the exact words of
 * the check, which people search for and match rules on. Here the line is read at
 * a glance. Anything not recognised is left as it is.
 */
export const plainWords = (text: string): string => {
  const tasks = /^Running (\d+) of (\d+) desired tasks$/i.exec(text);
  if (tasks) return copies(Number(tasks[1]), Number(tasks[2]));

  const health = /^Health is unhealthy(?: \(health check: (.+)\))?$/i.exec(text);
  if (health)
    return health[1] ? `Failing its health check: ${health[1]}` : 'Failing its health check';

  if (/^Disk health check failed: FAILED$/i.test(text)) return 'Failed its health check';

  const probe = /^Unreachable by (HTTP|ICMP|TCP) probe(?:: (.+))?$/i.exec(text);
  if (probe) {
    const kind = probe[1].toUpperCase();
    const status = /^HTTP (\d{3})$/i.exec(probe[2] ?? '');
    if (status) return `Answers with an error (HTTP ${status[1]})`;
    const said = PROBES[kind];
    return !probe[2] || /timed out$/i.test(probe[2]) ? said : `${said}: ${probe[2]}`;
  }
  const kind = /^Probe unreachable \((HTTP|ICMP|TCP)\)$/i.exec(text)?.[1];
  return kind ? PROBES[kind.toUpperCase()] : text;
};
