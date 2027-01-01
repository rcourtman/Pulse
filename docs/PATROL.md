# Patrol: a short guide

Patrol looks after what Pulse monitors. It checks everything every few minutes,
watches the things you ask it to watch, and can install updates at times you
choose. With an AI model connected, it can also look for problems the everyday
checks don't cover.

## What is on, and what you have to turn on

| Part | Needs an AI model | Plan | At the start |
| --- | --- | --- | --- |
| Everyday checks | No | Every plan | On |
| Your instructions, such as "tell me if it stops" | No, for the ones Patrol can read by itself | Every plan | None until you add one |
| Updates on a schedule | No | Pro | Off everywhere |
| AI checks | Yes | Every plan | On once you turn AI on, normally every 6 hours |
| AI looks for the cause and proposes or runs fixes | Yes | Pro | **Ask first**, until you choose another mode |

"Pro" here also covers the plans that include Pro's features, such as Business. A
license alone is not enough: these parts also need the Pulse Pro build of Pulse. If the
Patrol page says **Pulse Pro runtime required**, follow
[Activation succeeds but Pro features are unavailable](PULSE_PRO.md#activation-succeeds-but-pro-features-are-unavailable).

**In stable releases, Pulse shows Patrol only when AI is turned on.** That is
true even for the parts that never use AI. What you already gave Patrol stays in
sight after you turn AI off: an update schedule keeps the whole **Patrol** page, and
an instruction stays on its machine's **Patrol** tab.

Patrol without AI is in Preview. Alpha and beta builds show it. Stable releases and
release candidates don't, and no setting turns it on.

## Turn it on

1. Open **Settings → Pulse Intelligence → Provider & Models**.
2. Turn on the switch at the top. If no provider is set up yet, Pulse asks for
   one. It can be a cloud provider or a model on your own hardware.
3. Open **Patrol** in the navigation. The first sentence says how many things it
   checked.

In a build that shows Patrol without AI, skip the first two steps. If there is no
**Patrol** in the navigation, open a VM, container or machine and use its
**Patrol** tab.

A cloud provider receives details about your systems, so read
[AI privacy](AI.md#privacy) first.

Under **Settings → Pulse Intelligence → Patrol**, **Everyday checks** turns the
checks without AI on or off, and **How often** sets the schedule of the AI checks.
An alert or an unusual reading can also start an AI check. See
[Schedule and triggers](AI.md#schedule-and-triggers). If you had AI on and Patrol
off when Pulse first got the everyday checks, they start turned off.

## The Patrol page

- **Overview** lists what needs you. **What Patrol checks** has one line per check,
  also for what it can't check, with the reason.
- **Your instructions** has your update schedules, under **Automatic updates**, and
  what you asked it to watch.
- **Activity** is the record of what Patrol noticed, updated and skipped.

Alpha and beta builds also have a **Summary** page. Where it is shown, most of what
needs you is listed there instead.

## What it does by itself

Every 5 minutes Patrol looks at the data Pulse already has. It asks for your
attention when:

- Pulse can't reach a machine, or a container keeps restarting, fails its health
  check or stopped with an error
- a disk or pool reports trouble, is 90% full, or will be full within a week
- the last Proxmox backup of a guest failed, or the last good one is over 30 days old
- security updates, or a restart to finish updating, have waited for a week
- an install stopped halfway, or the system no longer gets free security fixes

A guest that is merely switched off is only noted. These checks change nothing,
use no AI and send no notifications. To get a message, use
[alerts](ALERTING.md) or give Patrol an instruction.

If something on the list is fine for you, select **This is fine**. Patrol stops
asking until the problem has cleared up and come back.

## Tell it what to look after

Open a VM, container or machine, choose **Patrol** and write what you want, for
example:

> Tell me if it stops, or if memory stays over 90%

Select **Continue**. Patrol shows how it understood each part and starts nothing
until you select **Start watching**. To cover several machines with one
instruction, use **Patrol → Your instructions → Add instruction** and choose them
under **Where**. If you choose none, it covers everything.

Without AI, Patrol can watch whether something stops, whether a disk fills up, and
limits you set for disk, CPU, memory or temperature. It can also watch Pi-hole 6,
Radarr, Sonarr and qBittorrent once you
[connect them](AI.md#watch-what-an-app-is-doing).

For anything else, a connected AI model tries to work out how to watch it. The
status next to the instruction tells you whether it could. Don't put passwords
in an instruction: AI checks send its text to your provider.

When Patrol reads an instruction by itself, a problem becomes an ordinary alert and
goes to your alert destinations. If notifications are off, the **Patrol** tab says so.
An instruction only watches. It never updates or restarts anything. For updates, set a
schedule.

## Let it install updates (Pro)

On **Patrol → Your instructions**, select **Choose what to keep updated**. Tick
what you want and set the days and hours. For one machine, open its **Patrol** tab
and select **Keep it updated**. A new schedule suggests every day between 03:00 and
05:00. A window must be at least one hour long. Services can restart briefly while an
update installs.

| What | What it needs |
| --- | --- |
| Debian, Ubuntu and other systems with APT, also in a VM | The Pulse agent inside, with commands and package update checks turned on |
| An LXC container with such a system | The same agent on its Proxmox node, or one inside the container |
| A Docker container | Commands turned on for the agent on its host |

On an APT system, the agent has to run as its systemd service. Commands and package
update checks are off until you [turn them on for the agent](UNIFIED_AGENT.md). Patrol says why it can't update
something yet.

For each update, Patrol:

1. looks for new updates first, if none seem to be waiting
2. checks for a recent backup of a Proxmox VM or LXC container. A new schedule
   asks for one from the last 7 days. You can change that under **Only with a
   backup from**. If a backup is required and the guest's latest one failed or did
   not pass verification, Patrol waits, even when an older backup is recent enough
3. updates one thing at a time. When several wait for the same update, one gets it
   first, and the others wait until it has worked for 15 minutes
4. checks for 15 minutes that what worked before still works: that it runs, its
   availability checks and its connected app. If Patrol can't tell, it keeps looking
   for up to 30 minutes, and then the next one goes ahead

**Update now** doesn't wait for the window. The other rules, such as the backup,
still apply. A schedule works in every Patrol mode, also in **Watch only**, and
keeps running when you turn off the everyday checks.

## What the AI may do

AI checks look for problems and report them. What happens next depends on the
**Patrol mode**. With Pro, you choose it under **Mode and automation** on the Patrol
page:

| Mode | What Patrol does with a problem |
| --- | --- |
| **Watch only** | Reports it. The only mode without Pro |
| **Ask first** | Looks for the cause and proposes a fix. Every fix waits for your approval |
| **Safe auto-fix** | Also runs low-risk fixes for warnings by itself. Critical problems and all other fixes wait for your approval |
| **Autopilot** | Also runs other fixes that Pulse allows without approval, for critical problems too. You have to confirm the risk first |

[Patrol modes](AI_AUTONOMY.md#actions-that-may-run-by-themselves) lists which actions
can run by themselves.

Without Pro, AI checks run at most once an hour. If you set a **30-day Budget** under
**Provider & Models**, they pause when Pulse's estimate reaches it. Everyday checks, instructions Patrol reads by itself and update
schedules carry on.

## What it never does

A scheduled update never:

- restarts a machine. Patrol tells you when a restart is needed
- removes a package
- updates a Proxmox VE, Backup Server or Mail Gateway machine itself. Do that in
  Proxmox
- updates a container from a registered Compose file, or one whose network other
  containers use. Those need your review each time
- goes back to the old version when something stops working afterwards
- touches a machine marked **Never auto-remediate**. You set that on the machine's
  **Manage** tab

The everyday checks and instructions never change anything on your machines.

## Stop it

| To stop | Do this |
| --- | --- |
| Everything that changes something | **Patrol → Your instructions → Stop all changes**. Administrators only |
| Updates for one thing | **Turn off** next to it, under **Your instructions** |
| One instruction | **Pause** or **Remove** on that machine's **Patrol** tab, or **Pause** or **Delete** under **Your instructions** |
| The everyday checks | **Everyday checks** under **Settings → Pulse Intelligence → Patrol** |
| The AI checks | The switch next to **AI checks** on the Patrol page |

**Stop all changes** covers updates, fixes and actions that people start in Pulse,
until somebody selects **Allow changes again**. An update that has already begun is
finished. It doesn't cover updates of Pulse itself.

Turning AI off does not stop update schedules or the instructions Patrol reads by
itself. If **Patrol** is then gone from the navigation, use the machine's **Patrol**
tab to stop its instructions.

## When it waits or fails

Look under **Patrol → Your instructions** first. It gives the reason for each machine
or container.

| What you see | What to do |
| --- | --- |
| Something else gets the same updates first | Nothing. Patrol goes on once it knows how that went |
| Not installed, because of the backup | Make a backup, or change **Only with a backup from**. If the latest backup failed, fix that and let one succeed |
| Not installed, because the same updates went wrong on another machine | Sort out that machine, then select **Carry on** for it, or turn off its schedule |
| Commands or update checks are turned off, or an agent is missing | Follow the link next to the reason |
| This may be another machine than the one you chose | Check that it is the right one, then select **Carry on** |
| Patrol can't tell whether the updates finished | Check the package history on the machine, then select **Carry on** |
| An earlier install did not finish | Run `dpkg --audit` on the machine and repair its packages |
| Patrol did not get to it in the last window | Choose longer hours if it keeps happening |
| **No data** next to an instruction | Pulse can't read what it needs. The text next to it says why. It doesn't count as fine |
| An app is not answering | Check its address and password on the machine's **Patrol** tab. The Pulse server has to reach it |
| AI checks need setup, or **Fix setup** | Check the provider and model under **Settings → Pulse Intelligence** |

If a machine is too busy or an update can't start, nothing is changed. Patrol tries
again every 10 to 15 minutes, up to 8 times in the same window.

If an update fails partway, or something stops working afterwards, Patrol tells
you through your alert destinations and installs nothing more there. Until you deal
with it, other machines don't get the same updates from Patrol either. Check the machine, go back to
the backup or earlier image if you need to, then select **Carry on**. Changing the
hours doesn't start it again.

## More

- [Everything about Patrol](AI.md#pulse-patrol)
- [Patrol modes and approvals](AI_AUTONOMY.md)
- [Plans](PULSE_PRO.md)
