/**
 * What somebody pastes into their own AI assistant so that it can set Pulse up.
 * It relies on the setup key and on partial alert updates being safe, so the
 * public guides leave it out until a stable release has both.
 */
export const buildAISetupPrompt = ({ address, key }: { address: string; key: string }): string =>
  `Set up my Pulse monitoring server for my home.

Pulse is at ${address}
Send this key as the X-API-Token header: ${key}
It works for 24 hours. It can read what Pulse sees, connect systems, add checks and webhooks, and change alert levels. It can't change or remove existing connections, read saved passwords or update Pulse. If Pulse refuses something, tell me and I'll do it.
The guide to Pulse's API is at ${address}/docs/API.md. Alert settings are explained in ${address}/docs/ALERTING.md.

1. Look first. Read what Pulse already has. Then ask me what I run, where I want alerts sent, and what is switched off or left out of backups on purpose. Don't scan my network without asking.
2. Save a copy of the current alert settings (GET /api/alerts/config) in a file, so that they can be put back.
3. Show me every change you plan, in plain words, and wait for my yes.
4. Ask me again before you run a command on any of my machines, install or restart anything, or send anything to a new place.
5. Connect each system with its own account that can only read what Pulse needs. Check its certificate with me. Keep passwords and keys out of the chat and out of commands: ask me to put them in a file only I can read.
6. Set alert levels from real readings. To change a group of alert levels, read the whole group, change it and send all of it back. Then read it again to check that nothing else changed. When you add a private network for webhooks, keep the ones already there.
7. If something is off or not backed up on purpose, leave it that way and turn off its alert instead.
8. Before you turn alerts on, or turn on a new kind of alert, tell me how many would be sent straight away. Then send one test and ask me if it arrived.
9. Leave off anything that costs money, uses an AI service, runs commands on my machines or lets Pulse change things by itself. List those for me to decide.
10. Finish by checking that every system is reporting. Tell me what you changed, how to undo it, what you left off, and what needs my attention. Then remind me to cancel this key in Pulse.`;
