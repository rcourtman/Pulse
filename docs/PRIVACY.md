# Privacy

Pulse is designed to run locally. By default, your monitoring data stays on your server.

## Usage Data

Pulse has one outbound usage-data scope: **outbound usage telemetry** to
help me understand active installations, release uptake, and feature use in
aggregate.

Commercial activation and license-recovery runtime records stay on the Pulse
instance where they were created. Pulse sends its license server only what
[Licence checks](#licence-checks) lists. The records are not exported to
third-party analytics, support diagnostics, or ordinary Settings surfaces.

### Outbound usage telemetry

Pulse includes outbound usage telemetry that is **enabled by default**. It sends a lightweight ping on startup and once every 24 hours with a rotating pseudonymous install ID to help me understand how many active installations exist, which releases are actually deployed, which features are in use, and whether Patrol control and governed Pulse Intelligence operations are being adopted.

The telemetry payload does not include hostnames, credentials, infrastructure identifiers, IP addresses, URLs, paths, locale, prompts, chat messages, command text, action output, token values, names, email addresses, or account identifiers. Lifecycle and outcome signals are deliberately limited to closed buckets, booleans, and aggregate counts. Local service-health signals are likewise limited to closed buckets, booleans, and normalized release versions. Four browser-derived workload-history milestones are counted locally at most once per browser session and sent only as rolling aggregate counts. Pulse does not send raw browser events or an event-level clickstream. The local service-health probe requests only Pulse's own bound listener and never transmits the listener address, request URL, response content, or raw failure text. See the full field list below.

While mock/demo fixture mode is enabled, Pulse suppresses outbound telemetry entirely: a mock-mode instance reports a synthetic fixture fleet rather than a real installation, so it never pings.

#### How to disable

- During first-run setup, switch off **Usage statistics** on the admin-account step, or
- **Settings → System → General → Outbound usage telemetry** (toggle off), or
- Set the environment variable `PULSE_TELEMETRY=false`, or the cross-tool `DO_NOT_TRACK=1`. If both are set, a valid `PULSE_TELEMETRY` value takes priority.

On a new install nothing is sent until setup creates the admin account, so the setup switch comes first. The first ping goes out about two minutes after that, and after that a startup ping follows each start by about two minutes. If you configured sign-in before the first start, for example with `PULSE_AUTH_USER` and `PULSE_AUTH_PASS` or proxy authentication, there is no setup step to wait for: use one of the environment variables above to decide first. Once sign-in is configured, if Pulse exits early with a startup or runtime service-health failure while telemetry is enabled, a bounded failure ping can be sent immediately (including the configured snapshot once the server is initialized). The setup and Settings switches stop every later ping, including failure reports. Setting `PULSE_TELEMETRY=false` or `DO_NOT_TRACK=1` before the first start prevents startup and failure pings as well. `PULSE_TELEMETRY=true` is a choice too, so Pulse then does not wait for setup.

#### How to inspect or rotate it

- **Settings → System → General → Preview payload** shows the heartbeat JSON built from the current runtime state without writing local telemetry state to disk. If no valid persisted install ID exists yet (or the existing ID has expired), the preview displays an illustrative UUID rather than creating or rotating `.install_id`, and enabling telemetry persists its own install ID when telemetry starts.
- **Settings → System → General → Reset ID** immediately rotates the local telemetry install ID and refreshes the previewed payload.
- Both the preview and outbound telemetry payloads aggregate resource counts from currently loaded organization monitors and read paid-license status from the loaded license service. Inactive organization monitors and unloaded license state are not initialized for telemetry, so those values can differ until those services are loaded.
- If telemetry is currently disabled, the preview still shows the fields and current aggregate counts from currently loaded services without writing local telemetry state.

#### Exactly what is sent

Every field is listed below with the reason it exists. Nothing else is included in the telemetry payload:

| Field | Example | Purpose |
|-------|---------|---------|
| Schema version | `28` | Identify the exact payload contract so old and new signals are not mixed silently |
| Sent at | `2026-07-23T08:30:00Z` | Date the individual heartbeat without sending a history of client activity |
| Install ID | `a1b2c3d4-...` | Distinguish active installations within one rotation window without tying telemetry to an account or person |
| Version | `6.0.0-rc.1` | Track the canonical release identity currently deployed |
| Version raw | `v6.0.0-rc.1-45-gabcdef` | Preserve the original build string when it differs so manual/dev builds do not pollute release reporting |
| Version channel | `stable`, `rc`, `prerelease`, `dev` | Distinguish published stable/RC assets from development or prerelease builds |
| Version build | `git.45.gabcdef` | Preserve build metadata for git-describe and other non-release builds |
| Version is development | `true`/`false` | Mark manual or source-built development installs explicitly |
| Version is published release | `true`/`false` | Mark whether the running build matches a published stable or RC release asset |
| Platform | `docker` or `binary` | Understand whether runtime behavior differs between container and non-container installs |
| OS | `linux` | See whether operating-system-specific issues exist |
| Arch | `amd64` | See whether CPU-architecture-specific issues exist |
| Event | `startup` or `heartbeat` | Distinguish startup pings and immediate startup/runtime failure reports (which also use `startup`, so counting `startup` rows can count a failing session more than once) from daily active-install heartbeats |
| Deployment method | `docker_compose`, `docker_run`, `container_other`, `systemd`, `binary_other`, or `other` | Compare coarse current-runtime installation evidence without sending an image name, filesystem path, command, or URL. Upgraded installs often fall back to `container_other` or `binary_other`, so this is not precise evidence of the original installation path |
| Known install age bucket | `under_1d`, `1_7d`, `8_30d`, `31_90d`, `91_365d`, or `over_365d` | Measure coarse time since Pulse first created the schema-v2 lifecycle record. For upgraded installs this is only a lower bound, not the original installation age |
| Activation stage | `started`, `secured`, `connected`, `monitoring`, or `outcome_observed` | Measure the highest coarse setup milestone reached without sending a user journey or event log |
| Time to first monitored resource bucket | `not_observed`, `present_at_first_observation`, `under_15m`, `15m_1h`, `1_6h`, `6_24h`, `1_3d`, `4_7d`, `8_30d`, or `over_30d` | Measure coarse time to initial monitoring value without sending exact timestamps or resource identity. `present_at_first_observation` keeps upgraded installs from being assigned an invented historical duration |
| Estate size bucket | `empty`, `1_10`, `11_50`, `51_200`, `201_1000`, or `over_1000` | Segment aggregate usage by approximate monitored-resource scale without adding a new identifier |
| Auth configured | `true`/`false` | See whether an installation has crossed the basic security setup milestone without sending auth type, usernames, or account data |
| Configured connections | `4` | Count configured monitoring connections in aggregate without sending connection names, addresses, credentials, or resource IDs |
| Monitoring active | `true`/`false` | Distinguish currently populated monitoring from historical activation without sending resource identity |
| Outcome observed 30d | `true`/`false` | See whether alert or notification outcome evidence exists in the aggregate windows without sending alert or notification content |
| PVE nodes | `3` | Understand Proxmox VE deployment size in aggregate |
| PBS instances | `1` | Understand Proxmox Backup Server adoption in aggregate |
| PMG instances | `0` | Understand Proxmox Mail Gateway adoption in aggregate |
| VMs | `25` | Understand approximate infrastructure scale in aggregate |
| Containers | `12` | Understand approximate LXC usage in aggregate |
| Agent hosts | `4` | Understand Pulse Agent adoption for node-local telemetry in aggregate |
| Docker hosts | `2` | Understand Docker monitoring adoption in aggregate |
| Docker containers | `18` | Understand Docker / Podman workload scale in aggregate |
| Kubernetes clusters | `0` | Understand Kubernetes monitoring adoption in aggregate |
| Kubernetes nodes | `3` | Understand Kubernetes node scale in aggregate |
| Kubernetes pods | `42` | Understand Kubernetes workload scale in aggregate |
| Kubernetes deployments | `8` | Understand Kubernetes deployment adoption in aggregate |
| Storage pools | `6` | Understand storage monitoring adoption in aggregate |
| Physical disks | `24` | Understand disk-health monitoring adoption in aggregate |
| Ceph clusters | `1` | Understand Ceph monitoring adoption in aggregate |
| Network shares | `5` | Understand NAS/share monitoring adoption in aggregate |
| TrueNAS systems | `1` | Understand TrueNAS integration adoption in aggregate |
| TrueNAS VMs | `2` | Understand TrueNAS VM visibility adoption in aggregate |
| TrueNAS apps | `7` | Understand TrueNAS app visibility adoption in aggregate |
| VMware hosts | `3` | Understand VMware vSphere host monitoring adoption in aggregate |
| VMware VMs | `35` | Understand VMware vSphere VM monitoring adoption in aggregate |
| VMware datastores | `4` | Understand VMware datastore visibility adoption in aggregate |
| Availability targets | `9` | Understand agentless availability-check adoption in aggregate |
| Availability probe targets | `2` | Understand external-probe adoption in aggregate. Counts only, no agent names or addresses |
| Availability probe agents | `1` | Understand how many distinct probe agents installs deploy. Counts only |
| Availability push targets active 30d | `1` | Count enabled push availability checks that received a ping in the last 30 days, so adoption can be judged without sending check names, schedules, tokens, addresses, or messages. Stays `0` in builds that do not offer push checks yet |
| Agent hosts commands enabled | `1` | Count agent hosts whose owner turned on commands, so changes that need commands can be judged by how many owners they reach. A count only, never which hosts |
| Docker hosts failure logs enabled | `0` | Count Docker hosts whose owner turned on the last log lines of a failed container. A count only, never which hosts or any log text |
| AI enabled | `true`/`false` | See whether AI features are actually used before expanding or removing them |
| Patrol enabled | `true`/`false` | See whether proactive AI health patrol is used |
| Discovery enabled | `true`/`false` | See whether network subnet discovery is used |
| Notifications enabled | `true`/`false` | See whether alert notification delivery is configured |
| AI actions enabled | `true`/`false` | See whether AI control tools are enabled without sending action history or command content |
| Active alerts | `4` | Understand how noisy or quiet installations are in aggregate |
| Alerts fired 30d | `18` | Count unique locally retained alert occurrences in the current 30-day window without sending alert text, resource IDs, or timestamps |
| Alerts acknowledged 30d | `7` | Count acknowledgements in the current 30-day window without sending actors, reasons, alert IDs, or timestamps |
| Alerts resolved 30d | `12` | Count resolved alert records in the current 30-day window without sending resolution details, alert IDs, or resource IDs |
| Active alerts info | `1` | Count currently active info alerts without sending alert content or identity |
| Active alerts warning | `2` | Count currently active warning alerts without sending alert content or identity |
| Active alerts critical | `1` | Count currently active critical alerts without sending alert content or identity |
| Active alerts age under 1h | `1` | Count active alerts in the closed under-one-hour age bucket without sending timestamps |
| Active alerts age 1h 24h | `2` | Count active alerts in the closed one-hour-to-one-day age bucket without sending timestamps |
| Active alerts age 1d 7d | `1` | Count active alerts in the closed one-day-to-seven-day age bucket without sending timestamps |
| Active alerts age 7d plus | `0` | Count active alerts in the closed seven-days-or-more age bucket without sending timestamps |
| Alerts fired info 30d | `2` | Count info alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts fired warning 30d | `10` | Count warning alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts fired critical 30d | `6` | Count critical alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts resolved info 30d | `1` | Count resolved info alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts resolved warning 30d | `7` | Count resolved warning alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts resolved critical 30d | `4` | Count resolved critical alert occurrences in the current 30-day window without sending alert content or identity |
| Alerts resolution under 15m 30d | `3` | Count resolved occurrences in the closed under-15-minute duration bucket without sending timestamps |
| Alerts resolution 15m 1h 30d | `2` | Count resolved occurrences in the closed 15-minute-to-one-hour duration bucket without sending timestamps |
| Alerts resolution 1h 24h 30d | `5` | Count resolved occurrences in the closed one-hour-to-one-day duration bucket without sending timestamps |
| Alerts resolution 1d 7d 30d | `2` | Count resolved occurrences in the closed one-day-to-seven-day duration bucket without sending timestamps |
| Alerts resolution 7d plus 30d | `0` | Count resolved occurrences in the closed seven-days-or-more duration bucket without sending timestamps |
| Alerts repeat occurrences 30d | `4` | Count occurrences after the first local occurrence of the same canonical alert identity, without sending that identity |
| Alerts snoozed occurrences 30d | `3` | Count occurrences with a durable suppression lifecycle transition |
| Alerts resolved while snoozed 30d | `2` | Count snoozed occurrences whose recovery transition arrived before an unsnooze transition |
| Alert manager tenants | `2` | Denominator for tenant-level alert configuration and persistence fields |
| Alert delivery active tenants | `2` | Count tenant alert managers with delivery enabled and activation state active |
| Alert flapping enabled tenants | `2` | Count tenant alert managers with flapping detection configured, not detected flapping episodes |
| Alert intent policy configured tenants | `1` | Count tenant alert managers with an explicitly revised default, resource-type, or resource intent policy |
| Alert event history authoritative tenants | `2` | Count tenant alert managers whose durable event history is authoritative |
| Alert active state authoritative tenants | `2` | Count tenant alert managers whose durable active-state projection is authoritative |
| Alert active state persistence degraded tenants | `0` | Count tenant alert managers carrying the fixed local degraded-state marker |
| Notification attempts 7d | `14` | Count delivery attempts, including retry attempts, in the locally retained seven-day queue window without sending recipients, endpoints, titles, or message content |
| Notification deliveries 7d | `11` | Count successfully delivered queue records in the local seven-day window without sending channel, recipient, endpoint, or content |
| Notification failures 7d (terminal in schema v3) | `3` | Count terminal failed or dead-lettered delivery outcomes in the local seven-day window without sending retry-attempt failures, error text, endpoint, recipient, or message content |
| Notification failures authentication 7d (schema v5) | `1` | Count terminal failures classified locally as credential or permission failures without sending raw errors, provider names, endpoints, recipients, or message content |
| Notification failures rate limited 7d (schema v5) | `0` | Count terminal failures classified locally as provider rate limiting without sending provider identity or response content |
| Notification failures connectivity 7d (schema v5) | `2` | Count terminal failures classified locally as DNS, timeout, or connection failures without sending addresses, hosts, or raw errors |
| Notification failures TLS 7d (schema v5) | `0` | Count terminal failures classified locally as certificate or TLS failures without sending certificates, hostnames, or raw errors |
| Notification failures configuration 7d (schema v5) | `0` | Count terminal failures classified locally as missing or invalid destination configuration without sending configuration values |
| Notification failures rejected 7d (schema v5, new schema v15 classifications are HTTP 4xx) | `0` | Count terminal failures classified locally as destination request or payload rejection without sending response or payload content. Schema v5-v14 included destination HTTP 5xx responses, and those locally retained rows can remain in this rolling count for up to seven days after upgrade |
| Notification failures server error 7d (schema v15) | `0` | Count terminal failures classified locally as destination server-side or temporary failures (HTTP 5xx responses, the temporary HTTP 423 Locked and 425 Too Early responses, and transient SMTP 4xx replies) without sending response content, destination identity, or provider identity |
| Notification failures unknown 7d (schema v5) | `0` | Count terminal failures that do not match another fixed class without sending raw errors |
| Alert AI enabled | `true`/`false` | See whether AI analysis on alert firing is switched on, without sending alert content, resource identifiers, or analysis text |
| AI provider class | `local` | See one closed bucket for how the Patrol (or default) model is reached: `none`, `local` (Ollama or a private-network OpenAI-compatible endpoint), `cloud_byok` (a hosted provider with your own key), `cloud_subscription` (the Codex or Claude CLI subscription route), `hosted_legacy` (the retired Pulse-hosted route), or `unknown` (a provider Pulse does not recognise), without sending the provider, model name, endpoint, or account |
| Relay enabled | `true`/`false` | See whether remote-access features are being used |
| SSO enabled | `true`/`false` | See whether single-sign-on support is being used |
| Multi-tenant | `true`/`false` | See whether multi-tenant/runtime-org features are being used |
| Paid license | `true`/`false` | Distinguish free from paid posture without sending the exact commercial tier |
| Has API tokens | `true`/`false` | See whether token-based automation/integration is being used without sending token counts |
| RBAC custom roles | `3` | Count roles created by the operator, excluding the roles that ship built in, without sending role names, permissions, or scopes |
| RBAC user assignments | `7` | Count user-to-role assignments without sending usernames, role names, or permissions |
| Audit reads 30d | `41` | Count how many times an entitled operator opened or exported the audit log in the current 30-day telemetry window, without sending query filters, actors, ranges, or any audit event |
| Report schedules | `5` | Count configured scheduled reports without sending schedule names, report scope, formats, or delivery recipients |
| Report schedules enabled | `4` | Count scheduled reports that are switched on, without sending schedule names, scope, or recipients |
| Report schedules run 30d | `2` | Count scheduled reports that last ran inside the current 30-day telemetry window, without sending run times or report contents. This legacy field counts recent attempts, not confirmed success |
| Reporting generated resources 30d (`reporting_generated_resources_30d`) | `1` | Successful generation attempts for this report kind, including retry generations and fully written direct downloads |
| Reporting generated vm inventory 30d (`reporting_generated_vm_inventory_30d`) | `1` | Successful generation attempts for this report kind, including retry generations and fully written direct downloads |
| Reporting generated backup health 30d (`reporting_generated_backup_health_30d`) | `1` | Successful generation attempts for this report kind, including retry generations and fully written direct downloads |
| Reporting generated patrol digest 30d (`reporting_generated_patrol_digest_30d`) | `1` | Successful generation attempts for this report kind, including retry generations and fully written direct downloads |
| Reporting successful resources periods 30d (`reporting_successful_resources_periods_30d`) | `1` | Distinct reporting windows of saved schedules whose successful final state was persisted, for this report kind |
| Reporting successful vm inventory periods 30d (`reporting_successful_vm_inventory_periods_30d`) | `1` | Distinct reporting windows of saved schedules whose successful final state was persisted, for this report kind |
| Reporting successful backup health periods 30d (`reporting_successful_backup_health_periods_30d`) | `1` | Distinct reporting windows of saved schedules whose successful final state was persisted, for this report kind |
| Reporting successful patrol digest periods 30d (`reporting_successful_patrol_digest_periods_30d`) | `1` | Distinct reporting windows of saved schedules whose successful final state was persisted, for this report kind |
| Reporting repeat resources periods 30d (`reporting_repeat_resources_periods_30d`) | `1` | Those successful windows with another distinct successful window on the same schedule observed within 90 days. Retries and same-period reruns are excluded |
| Reporting repeat vm inventory periods 30d (`reporting_repeat_vm_inventory_periods_30d`) | `1` | Those successful windows with another distinct successful window on the same schedule observed within 90 days. Retries and same-period reruns are excluded |
| Reporting repeat backup health periods 30d (`reporting_repeat_backup_health_periods_30d`) | `1` | Those successful windows with another distinct successful window on the same schedule observed within 90 days. Retries and same-period reruns are excluded |
| Reporting repeat patrol digest periods 30d (`reporting_repeat_patrol_digest_periods_30d`) | `1` | Those successful windows with another distinct successful window on the same schedule observed within 90 days. Retries and same-period reruns are excluded |
| Reporting saved 30d (`reporting_saved_30d`) | `1` | Successfully saved scheduled report files, including separate retry attempts |
| Reporting email accepted 30d (`reporting_email_accepted_30d`) | `1` | Scheduled email attempts accepted by SMTP. This does not establish inbox receipt |
| Reporting delivery failed 30d (`reporting_delivery_failed_30d`) | `1` | Scheduled delivery attempts with a definite failure, including preflight failures and attempts later retried |
| Reporting delivery unconfirmed 30d (`reporting_delivery_unconfirmed_30d`) | `1` | Scheduled delivery attempts with uncertain acceptance, including interrupted sending recovered after restart |
| Reporting data complete 30d (`reporting_data_complete_30d`) | `1` | Generated backup-health reports with complete source data |
| Reporting data incomplete 30d (`reporting_data_incomplete_30d`) | `1` | Generated backup-health reports with partial or incomplete source data |
| Reporting data unavailable 30d (`reporting_data_unavailable_30d`) | `1` | Generated backup-health reports with unavailable source data |
| Reporting telemetry available (`reporting_telemetry_available`) | `true`/`false` | Whether the local aggregate tally could be read and retained. False means unmeasured, not zero usage |
| Reporting observation days (`reporting_observation_days`) | `1` | Elapsed UTC days since the local tally began, capped at 30. This does not imply continuous uptime |
| Reporting resources active days 30d (`reporting_resources_active_days_30d`) | `2` | Distinct UTC days with successful generation for this kind, including direct downloads. Multiple same-day attempts count once, with a maximum of 30 days |
| Reporting vm inventory active days 30d (`reporting_vm_inventory_active_days_30d`) | `2` | Distinct UTC days with successful generation for this kind, including direct downloads. Multiple same-day attempts count once, with a maximum of 30 days |
| Reporting backup health active days 30d (`reporting_backup_health_active_days_30d`) | `2` | Distinct UTC days with successful generation for this kind, including direct downloads. Multiple same-day attempts count once, with a maximum of 30 days |
| Reporting patrol digest active days 30d (`reporting_patrol_digest_active_days_30d`) | `2` | Distinct UTC days with successful generation for this kind, including direct downloads. Multiple same-day attempts count once, with a maximum of 30 days |
| Agent profiles | `9` | Count configured agent profiles without sending profile names, targets, or profile contents |
| Update attempts 30d | `2` | Count update attempts recorded in the current 30-day telemetry window without sending download URLs, logs, or command output |
| Update successes 30d | `1` | Count successful update attempts in the current 30-day telemetry window |
| Update failures 30d | `1` | Count failed or rolled-back update attempts in the current 30-day telemetry window without sending raw errors, logs, URLs, or command output |
| Update last failure category | `download` | Send only a coarse category for the latest update failure, such as `download`, `signature`, `checksum`, `disk_space`, `extract`, `backup`, `apply`, `restart`, `rolled_back`, `cancelled`, `interrupted` (Pulse stopped before the update finished), or `unknown` |
| Update channel | `stable` or `rc` | Report which update channel the install follows, so a preview build on the stable channel can be told apart from one on the preview channel |
| Update check outcome | `up_to_date`, `available`, `no_release`, `rate_limited`, `network_error`, `metadata_error`, `skipped`, `error`, or `not_checked` | Classify the most recent update check on that channel into one fixed category without sending versions, release URLs, or error text, so a check that cannot complete is distinguishable from an offered update that was not applied |
| Update available | `true`/`false` | Report whether that last check offered a newer release, without sending which release |
| Service health observed | `true`/`false` | Distinguish a release that performed the bounded local UI/API self-check from an older release with no signal |
| Service health healthy | `true`/`false` | Report whether Pulse's locally bound listener served a healthy API response, UI document, and every referenced local frontend asset without sending an address, URL, response, or error text |
| Service health failure category | `listener`, `startup`, `runtime`, `api_connectivity`, `timeout`, `api_status`, `ui_status`, `frontend_assets`, or `unknown` | Classify a failed local self-check or startup path into one fixed category without sending the listener address, request URL, HTTP body, asset name, IP address, or raw error |
| Service health cohort | `first_observation`, `same_version`, or `version_change` | Mark whether this direct observation is the first schema-v13 observation, another observation of the same release, or the first observed state after a release-version change |
| Service health previous version | `6.4.0` | Retain only the normalized immediately previous Pulse release identity so aggregate reporting can compare a post-upgrade before/after cohort without treating rolling counters as new-release activity |
| Service health previous observed | `true`/`false` | State whether the immediately previous release recorded the bounded local service-health signal |
| Service health previous healthy | `true`/`false` | State whether that immediately previous release's last bounded local observation was healthy, without retaining its address, URL, response, asset names, or failure text |
| Node test attempts 30d | `3` | Count node connection tests that reached the connection stage in the current 30-day telemetry window, without sending hostnames, addresses, credentials, or error text |
| Node test failures 30d | `2` | Count those connection tests that could not reach or authenticate against the target, so an install that tried to add a node and failed is distinguishable from one that never attempted it, without sending hostnames, addresses, credentials, or error text |
| Pulse Intelligence loop configured | `true`/`false` | See whether Assistant, Patrol, governed actions, or external-agent access is configured so adoption can be measured without sending configuration details |
| Pulse Intelligence loop active 30d | `true`/`false` | See whether Assistant, Patrol, external-agent, or governed-action activity occurred in the current 30-day telemetry window |
| Pulse Intelligence complete operations loop 30d | `true`/`false` | See whether Patrol issue activity reached an approved or rejected governed-action decision without sending prompts, findings, resource identifiers, command text, or action output |
| Pulse Intelligence approved execution loop 30d | `true`/`false` | See whether Patrol issue activity reached an approved governed action attempt without sending action details |
| Pulse Intelligence resolved operations loop 30d | `true`/`false` | See whether Patrol issue activity reached resolution with an approved action success without sending prompts, findings, resource identifiers, command text, or action output |
| Pulse Intelligence Patrol control completed operations loop 30d | `true`/`false` | See whether a Patrol mode starter, Patrol issue activity, contextual Assistant or external-agent collaboration, and either a rejected governed decision or an approved governed decision with a verified outcome occurred without sending prompt text, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Patrol control resolved operations loop 30d | `true`/`false` | See whether a Patrol mode starter, Patrol issue activity, contextual Assistant or external-agent collaboration, an approved governed decision, and a verified outcome occurred without sending prompt text, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Patrol control paid completed operations loop 30d | `true`/`false` | See whether the install currently has a paid license and Patrol mode reached a governed decision without sending the exact tier, checkout details, account links, prompts, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Patrol control paid resolved operations loop 30d | `true`/`false` | See whether the install currently has a paid license and Patrol mode reached a resolved issue without sending the exact tier, checkout details, account links, prompts, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Pro activation completed operations loop 30d | `true`/`false` | Compatibility mirror of the Patrol control completed field for historical aggregate reporting without sending prompt text, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Pro activation resolved operations loop 30d | `true`/`false` | Compatibility mirror of the Patrol mode resolved field for historical aggregate reporting without sending prompt text, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Pro activation paid completed operations loop 30d | `true`/`false` | Compatibility mirror of the paid Patrol mode decision field for historical aggregate reporting without sending exact tier, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence Pro activation paid resolved operations loop 30d | `true`/`false` | Compatibility mirror of the paid Patrol mode resolved field for historical aggregate reporting without sending exact tier, checkout details, account links, token details, resource identifiers, command text, or action output |
| Pulse Intelligence governed action active 30d | `true`/`false` | See whether Patrol or Assistant reached action planning, approval, approve/reject decision, or approved-action depth in the current 30-day telemetry window without sending action details |
| Pulse Intelligence Assistant operations loop 30d | `true`/`false` | See whether Assistant collaboration specifically reached the Patrol issue plus approved/rejected governed-action path without sending prompts, chat messages, tool details, findings, command text, or action output |
| Pulse Intelligence Assistant approved execution loop 30d | `true`/`false` | See whether Assistant collaboration specifically reached approved governed-action execution in the 30-day window without sending prompts, chat messages, command text, actors, or action output |
| Pulse Intelligence Assistant approved action success loop 30d | `true`/`false` | See whether Assistant collaboration specifically reached approved action success in the 30-day window without sending prompts, chat messages, verification details, command text, or action output |
| Pulse Intelligence Assistant resolved operations loop 30d | `true`/`false` | See whether Assistant collaboration specifically reached Patrol resolution plus approved action success in the 30-day window without sending findings, prompts, chat messages, verification details, command text, or action output |
| Pulse Intelligence external agent operations loop 30d | `true`/`false` | See whether direct external-agent or MCP collaboration reached the Patrol issue plus approved/rejected governed-action path without sending route parameters, prompts, resource identifiers, command text, or action output |
| Pulse Intelligence external agent approved execution loop 30d | `true`/`false` | See whether direct external-agent or MCP collaboration reached approved governed-action execution in the 30-day window without sending route parameters, command text, actors, or action output |
| Pulse Intelligence external agent approved action success loop 30d | `true`/`false` | See whether direct external-agent or MCP collaboration reached approved action success in the 30-day window without sending route parameters, command text, verification details, or action output |
| Pulse Intelligence external agent resolved operations loop 30d | `true`/`false` | See whether direct external-agent or MCP collaboration reached Patrol resolution plus approved action success in the 30-day window without sending findings, route parameters, command text, verification details, or action output |
| Pulse Intelligence MCP adapter operations loop 30d | `true`/`false` | See whether the `pulse-mcp` adapter specifically reached the Patrol issue plus approved/rejected governed-action path without sending prompts, tool inputs, route parameters, resource identifiers, command text, or action output |
| Pulse Intelligence MCP adapter approved execution loop 30d | `true`/`false` | See whether the `pulse-mcp` adapter specifically reached approved governed-action execution in the 30-day window without sending prompts, tool inputs, command text, actors, or action output |
| Pulse Intelligence MCP adapter approved action success loop 30d | `true`/`false` | See whether the `pulse-mcp` adapter specifically reached approved action success in the 30-day window without sending prompts, tool inputs, verification details, command text, or action output |
| Pulse Intelligence MCP adapter resolved operations loop 30d | `true`/`false` | See whether the `pulse-mcp` adapter specifically reached Patrol resolution plus approved action success in the 30-day window without sending findings, prompts, tool inputs, verification details, command text, or action output |
| Pulse Intelligence operations loop starter requests 30d | `3` | Count shared Patrol-work starter requests in the current 30-day telemetry window without sending prompt text, chat messages, tool inputs, resource IDs, or request details |
| Pulse Intelligence Assistant operations loop starter requests 30d | `2` | Count Assistant requests for shared Patrol work in the current 30-day telemetry window without sending prompt text, chat messages, resource IDs, or request details |
| Pulse Intelligence Patrol operations loop starter requests 30d | `1` | Count Patrol work starter requests in the current 30-day telemetry window without sending prompt text, findings, resource IDs, or request details |
| Pulse Intelligence Patrol control operations loop starter requests 30d | `1` | Count Patrol work, Patrol-mode, and historical entry-point requests for shared Patrol work in the current 30-day telemetry window without sending prompt text, checkout details, account links, resource IDs, or request details |
| Pulse Intelligence Pro activation operations loop starter requests 30d | `1` | Count historical entry-point requests for Patrol mode in the current 30-day telemetry window without sending prompt text, checkout details, account links, resource IDs, or request details |
| Pulse Intelligence MCP operations loop starter requests 30d | `1` | Count `pulse-mcp` requests for shared Patrol work in the current 30-day telemetry window without sending prompt text, tool inputs, resource IDs, route parameters, or request details |
| Pulse Intelligence Assistant AI calls 30d | `18` | Count Assistant model calls in the current 30-day telemetry window without sending prompts, responses, session IDs, or chat text |
| Pulse Intelligence Assistant context AI calls 30d | `7` | Count Assistant model calls tied to a governed resource, finding, handoff, or action context in the current 30-day telemetry window without sending prompts, responses, session IDs, resource IDs, finding IDs, or chat text |
| Pulse Intelligence Assistant tool calls 30d | `11` | Count Assistant tool calls in the current 30-day telemetry window without sending tool names, tool inputs, tool outputs, prompts, responses, session IDs, resource IDs, finding IDs, command text, or chat text |
| Pulse Intelligence Patrol AI calls 30d | `6` | Count Patrol model calls in the current 30-day telemetry window without sending provider-bound context or findings text |
| Pulse Intelligence Patrol runs 30d | `12` | Count Patrol runs in the current 30-day telemetry window |
| Pulse Intelligence Patrol new findings 30d | `5` | Count new findings produced by Patrol in the current 30-day telemetry window without sending finding IDs or details |
| Pulse Intelligence Patrol investigation telemetry available | `true`/`false` | Whether the independent investigation ledger can be read completely. False means unmeasured, never zero outcomes |
| Pulse Intelligence Patrol investigation observation days | `0` to `30` | Elapsed age of the independent observation window, capped at 30. Not continuous uptime or historical coverage before upgrade |
| Pulse Intelligence Patrol investigation runs 30d | `12` | Count distinct closed investigation runs independently of finding cleanup. Repeated investigations count separately. Replay and later action transitions update the same run |
| `pulse_intelligence_patrol_investigation_runs_resolved_30d` | `0` | Count closed runs whose current outcome is `resolved`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_queued_30d` | `0` | Count closed runs whose current outcome is `fix_queued`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_executed_30d` | `0` | Count closed runs whose current outcome is `fix_executed`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_rejected_30d` | `0` | Count closed runs whose current outcome is `fix_rejected`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_failed_30d` | `0` | Count closed runs whose current outcome is `fix_failed`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_verified_30d` | `0` | Count closed runs whose current outcome is `fix_verified`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_verification_failed_30d` | `0` | Count closed runs whose current outcome is `fix_verification_failed`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_fix_verification_unknown_30d` | `0` | Count closed runs whose current outcome is `fix_verification_unknown`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_needs_attention_30d` | `0` | Count closed runs whose current outcome is `needs_attention`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_cannot_fix_30d` | `0` | Count closed runs whose current outcome is `cannot_fix`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_timed_out_30d` | `0` | Count closed runs whose current outcome is `timed_out`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_interrupted_30d` | `0` | Count closed runs whose current outcome is `interrupted`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_unclassified_30d` | `0` | Count closed runs whose current outcome is `unclassified`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_runs_failed_30d` | `0` | Count closed runs whose current outcome is `failed`. These fixed buckets partition the run total |
| `pulse_intelligence_patrol_investigation_handoff_human_decision_30d` | `0` | Count attention/cannot-fix handoffs attributed to `human_decision`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_missing_evidence_30d` | `0` | Count attention/cannot-fix handoffs attributed to `missing_evidence`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_unsupported_remediation_30d` | `0` | Count attention/cannot-fix handoffs attributed to `unsupported_remediation`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_unspecified_30d` | `0` | Count attention/cannot-fix handoffs attributed to `unspecified`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_commands_disabled_30d` | `0` | Count attention/cannot-fix handoffs attributed to `commands_disabled`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_guest_actions_unavailable_30d` | `0` | Count attention/cannot-fix handoffs attributed to `guest_actions_unavailable`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_action_expired_30d` | `0` | Count attention/cannot-fix handoffs attributed to `action_expired`. Fixed categories only, no reason text |
| `pulse_intelligence_patrol_investigation_handoff_planning_failed_30d` | `0` | Count attention/cannot-fix handoffs attributed to `planning_failed`. Fixed categories only, no reason text |
| Pulse Intelligence Patrol investigations 30d | `3` | Count findings investigated by Patrol in the current 30-day telemetry window without sending finding IDs, resource IDs, or details |
| Pulse Intelligence Patrol resolved findings 30d | `2` | Count findings resolved or fix-verified in the current 30-day telemetry window without sending finding IDs, resource IDs, fix details, or verification detail |
| Pulse Intelligence Patrol blocked cause | `provider_not_configured` | See one fixed machine cause code when Patrol is enabled but blocked from running, so an install whose Patrol can never work is distinguishable from one that runs and finds nothing, without sending blocked-reason text, provider endpoints, model names, error text, or configuration |
| Pulse Intelligence Patrol autonomy level | `approval` | See the effective Patrol mode after licence and Autopilot acknowledgement gating (`monitor`, `approval`, `assisted`, or `full`) without sending acknowledgement text, actors, or timestamps |
| Pulse Intelligence Patrol input tokens bucket 30d | `5m_20m` | See one coarse bucket (`zero`, `under_1m`, `1m_5m`, `5m_20m`, `20m_plus`) for Patrol prompt-token volume in the current 30-day telemetry window without sending exact token counts, prices, providers, models, prompts, or responses |
| Pulse Intelligence Patrol output tokens bucket 30d | `100k_500k` | See one coarse bucket (`zero`, `under_100k`, `100k_500k`, `500k_2m`, `2m_plus`) for Patrol completion-token volume in the current 30-day telemetry window without sending exact token counts, prices, providers, models, prompts, or responses |
| Pulse Intelligence Patrol investigation outcome fix verified 30d | `1` | Count investigated findings whose latest outcome is a verified fix in the current 30-day telemetry window without sending finding IDs, resource IDs, or fix details |
| Pulse Intelligence Patrol investigation outcome fix queued 30d | `2` | Count investigated findings whose latest outcome is a fix awaiting approval without sending finding IDs, resource IDs, or plan details |
| Pulse Intelligence Patrol investigation outcome fix executed 30d | `0` | Count investigated findings whose latest outcome is a fix that ran and is awaiting verification without sending finding IDs, resource IDs, command text, or output |
| Pulse Intelligence Patrol investigation outcome fix rejected 30d | `1` | Count investigated findings whose latest outcome is an operator-rejected fix without sending finding IDs, resource IDs, actors, or reasons |
| Pulse Intelligence Patrol investigation outcome fix failed 30d | `0` | Count investigated findings whose latest outcome is a fix that failed or failed verification without sending finding IDs, resource IDs, command text, error text, or output |
| Pulse Intelligence Patrol investigation outcome fix verification unknown 30d | `3` | Count investigated findings whose latest fix ran but could not be independently verified without sending finding IDs, resource IDs, or verification detail |
| Pulse Intelligence Patrol investigation outcome resolved 30d | `1` | Count investigated findings whose latest outcome is resolved without sending finding IDs, resource IDs, or details |
| Pulse Intelligence Patrol investigation outcome needs attention 30d | `4` | Count investigated findings whose latest outcome requires operator attention without sending finding IDs, resource IDs, or the investigation text |
| Pulse Intelligence Patrol investigation outcome cannot fix 30d | `2` | Count investigated findings Patrol concluded it cannot fix without sending finding IDs, resource IDs, or the investigation text |
| Pulse Intelligence Patrol investigation outcome timed out 30d | `0` | Count investigated findings whose latest investigation timed out without sending finding IDs, resource IDs, or provider detail |
| Pulse Intelligence Patrol investigation outcome in progress 30d | `1` | Count investigated findings whose investigation is still pending or running at send time without sending finding IDs, resource IDs, or session IDs |
| Pulse Intelligence Patrol investigation outcome failed 30d | `0` | Count investigated findings whose investigation errored out before recording an outcome without sending finding IDs, resource IDs, or error text |
| Pulse Intelligence Patrol investigation outcome other 30d | `0` | Count investigated findings that finished without a typed outcome without sending finding IDs, resource IDs, or details |
| Pulse Intelligence external agent enabled | `true`/`false` | See whether at least one token can use the external Pulse Intelligence agent/MCP surface without sending token counts, names, scopes, or values |
| Pulse Intelligence external agent used 30d | `true`/`false` | See whether an external-agent-capable API token reached a Pulse Intelligence agent/MCP route in the current 30-day telemetry window without sending token identity, route parameters, resource IDs, or request details |
| Pulse Intelligence MCP adapter used 30d | `true`/`false` | See whether the `pulse-mcp` adapter reached a Pulse Intelligence agent/MCP route in the current 30-day telemetry window without sending token identity, route parameters, resource IDs, prompts, or request details |
| Pulse Intelligence external agent context requests 30d | `8` | Count external-agent/MCP resource-context and fleet-context requests in the current 30-day telemetry window without sending resource IDs, route parameters, or request details |
| Pulse Intelligence external agent event stream requests 30d | `3` | Count external-agent/MCP event-stream requests in the current 30-day telemetry window without sending event content, route parameters, or request details |
| Pulse Intelligence external agent history read days 30d | `4` | Count the distinct days, 0 to 30, in the current 30-day telemetry window on which an external agent or MCP client successfully read change or metric history, so adoption of those reads can be judged without sending queries, resource IDs, time windows, results, or request counts |
| Pulse Intelligence external agent provisioning requests 30d | `2` | Count external-agent/MCP provisioning requests in the current 30-day telemetry window without sending discovered resources, credentials, route parameters, or request details |
| Pulse Intelligence external agent operator state requests 30d | `5` | Count external-agent/MCP operator-state requests in the current 30-day telemetry window without sending state payloads, route parameters, or request details |
| Pulse Intelligence external agent finding requests 30d | `4` | Count external-agent/MCP finding-list and finding-decision requests in the current 30-day telemetry window without sending finding IDs, finding text, route parameters, or request details |
| Pulse Intelligence external agent action requests 30d | `1` | Count external-agent/MCP action-plan, action-decision, and action-execution requests in the current 30-day telemetry window without sending command text, action output, route parameters, or request details |
| Pulse Intelligence action plans 30d | `4` | Count governed action plans in the current 30-day telemetry window without sending command text, resource IDs, or plan details |
| Pulse Intelligence approval requests 30d | `2` | Count approval-gated action requests in the current 30-day telemetry window without sending approvers, reasons, command text, or targets |
| Pulse Intelligence rejected action decisions 30d | `1` | Count rejected governed action decisions in the current 30-day telemetry window without sending approvers, reasons, command text, targets, or action IDs |
| Pulse Intelligence approved action decisions 30d | `1` | Count approved governed action decisions in the current 30-day telemetry window without sending approvers, reasons, command text, targets, or action IDs |
| Pulse Intelligence approved action attempts 30d | `1` | Count approved governed action attempts in the current 30-day telemetry window without sending action output, command text, or verification detail |
| Pulse Intelligence approved action successes 30d | `1` | Count approved governed actions that completed successfully in the current 30-day telemetry window without sending action output, command text, resource IDs, actors, reasons, or verification detail |
| Pulse Intelligence Patrol action plans 30d | `2` | Count governed action plans proposed from Patrol investigations in the current 30-day telemetry window without sending action IDs, finding IDs, investigation IDs, command text, resource IDs, or plan details |
| Pulse Intelligence Patrol approval requests 30d | `2` | Count approval-gated Patrol-origin actions in the current 30-day telemetry window without sending action IDs, finding IDs, approvers, reasons, command text, or targets |
| Pulse Intelligence Patrol rejected action decisions 30d | `1` | Count rejected Patrol-origin action decisions in the current 30-day telemetry window without sending action IDs, finding IDs, approvers, reasons, command text, or targets |
| Pulse Intelligence Patrol approved action decisions 30d | `1` | Count approved Patrol-origin action decisions in the current 30-day telemetry window without sending action IDs, finding IDs, approvers, reasons, command text, or targets |
| Pulse Intelligence Patrol approved action attempts 30d | `1` | Count approved Patrol-origin action attempts in the current 30-day telemetry window without sending action IDs, finding IDs, command text, output, resources, or verification detail |
| Pulse Intelligence Patrol approved action successes 30d | `1` | Count approved Patrol-origin actions that completed successfully in the current 30-day telemetry window without sending action IDs, finding IDs, command text, output, resources, actors, reasons, or verification detail |
| Pulse Intelligence approved action failures (pre-dispatch) 30d | `1` | Count approved governed actions refused before dispatch (for example an expired or drifted plan) in the current 30-day telemetry window without sending action output, command text, resource IDs, actors, or reasons |
| Pulse Intelligence approved action failures (execution) 30d | `1` | Count approved governed actions whose dispatched execution failed in the current 30-day telemetry window without sending action output, error text, command text, resource IDs, or actors |
| Pulse Intelligence approved action failures (unverified) 30d | `1` | Count approved governed actions that executed but whose outcome verification was not confirmed in the current 30-day telemetry window without sending verification evidence, action output, command text, resource IDs, or actors |
| Pulse Intelligence approved action stuck executing 30d | `1` | Count approved governed actions abandoned in the executing state in the current 30-day telemetry window without sending action output, command text, resource IDs, or actors |
| Pulse Intelligence approved action in flight 30d | `1` | Count approved governed actions still inside the legitimate execution window so the action-attempt total reconciles without sending action details |
| Pulse Intelligence approved action unclassified 30d | `1` | Count approved governed action attempts whose authoritative audit could not be classified so accounting gaps remain visible without sending action IDs or content |
| Pulse Intelligence approved action refusals plan stale 30d | `1` | Count pre-dispatch refusals caused by an expired, drifted, or legacy-unbound plan without sending plan or resource details |
| Pulse Intelligence approved action refusals: policy 30d | `1` | Count pre-dispatch refusals caused by an operator or policy safety control without sending policy, actor, resource, or command details |
| Pulse Intelligence approved action refusals: capability 30d | `1` | Count pre-dispatch refusals caused by a dry-run-only or unavailable capability without sending capability names, targets, or command details |
| Pulse Intelligence approved action refusals: target changed 30d | `1` | Count pre-dispatch refusals caused by target or inventory drift after planning without sending target, inventory, or command details |
| Pulse Intelligence approved action refusals: prerequisite 30d | `1` | Count pre-dispatch refusals caused by an unavailable inspection, busy or unhealthy package manager, or failed bounded preflight without sending raw errors, targets, or command details |
| Pulse Intelligence approved action refusals: contract 30d | `1` | Count pre-dispatch refusals caused by an invalid typed action contract without sending payloads, targets, or command details |
| Pulse Intelligence approved action refusals: uncoded 30d | `1` | Count pre-dispatch refusals that arrived with no machine reason code, which is what an agent older than the typed refusal contract reports, without sending raw error or action content |
| Pulse Intelligence approved action refusals: other 30d | `1` | Count pre-dispatch refusals not covered by the fixed categories without sending raw error or action content |
| Pulse Intelligence verified finding resolutions 30d | `1` | Count approved Patrol-origin actions whose execution succeeded and whose linked finding postcondition was independently confirmed, without sending finding IDs, action IDs, evidence, resources, or fix details |
| Pulse Intelligence approved action last failure reason 30d | `plan_drift` | See one fixed machine reason code for the most recent approved-action failure in the current 30-day telemetry window without sending error text, action output, command text, resource IDs, or actors |
| Successful history reads over 7d 30d (`successful_history_reads_over_7d_30d`) | `5` | Count successful GET responses for a history range longer than seven days that actually return a numeric metric point older than seven days. Includes successful cache hits, but excludes empty/recent-only results, denied requests, failed writes, cancelled requests, HEAD requests and synthetic data. Only a rolling count leaves the install, with no selected range, timestamp, metric value, resource, tenant, user or request identity |
| Workload history preview sessions 30d | `18` | Count browser sessions that successfully displayed a populated workload history preview, deduplicated locally once per session without sending a guest, user, route, timing, or browser identifier |
| Workload history scrub sessions 30d | `9` | Count browser sessions that inspected a point on a workload history graph, deduplicated locally once per session without sending coordinates, values, guests, or browser identity |
| Workload history range change sessions 30d | `6` | Count browser sessions that changed the workload history range, deduplicated locally once per session without sending the selected range or browser identity |
| Workload history details selection sessions 30d | `4` | Count browser sessions that chose the legacy Details hover mode, deduplicated locally once per session without sending subsequent interactions or browser identity |
| Infrastructure map open sessions 30d | `5` | Count browser sessions that opened the infrastructure map, deduplicated locally once per session without sending anything the map draws |
| Infrastructure map export sessions 30d | `2` | Count browser sessions that saved the map as an image, deduplicated locally once per session. The image is built and saved in the browser and is never sent |
| Infrastructure map export names hidden sessions 30d | `1` | Count browser sessions that saved an image with names hidden, deduplicated locally once per session without sending any name, address or network |
| Infrastructure map topology telemetry available | `true` | Report whether the dedicated local topology read-day tally file exists, parses cleanly, and has no unrecovered marker write failure or runtime history loss recorded in the 30-day window |
| Infrastructure map topology read days 30d | `4` | Count distinct UTC days (0 to 30) on which the server's `ResponseWriter` accepted a complete live `200 OK` `GET /api/agent/topology` body for an external API-token caller while the request context remained active, without sending nodes, edges, addresses, filters, or tokens |
| Infrastructure map topology cli days 30d | `2` | Subset of topology read days (0 to 30) for server reads tagged by the caller with `X-Pulse-Agent-Surface: pulse_cli`, without sending flags or output |
| Infrastructure map topology mcp days 30d | `2` | Subset of topology read days (0 to 30) for server reads tagged by the caller with `X-Pulse-Agent-Surface: pulse_mcp`, without sending arguments or output |
| Infrastructure map topology anonymized days 30d | `3` | Subset of topology read days (0 to 30) on which a completed topology read requested `anonymize=true` (or `--anonymize`) |
| Summary open sessions 30d | `6` | Count browser sessions that opened the Summary page, deduplicated locally once per session without sending anything the page lists. Stays `0` in versions that don't have the page yet |

Telemetry schema v3 corrects the meaning of `notification_failures_7d`: v2
counted every unsuccessful queue attempt, including attempts that later
succeeded on retry. V3 counts only terminal `failed` or dead-letter outcomes.
The adoption report keeps those schema cohorts separate, so legacy retry noise
is not compared with current terminal-delivery failures. This correction adds
no notification content or identity fields.

Telemetry schema v4 adds complete approved-action outcome accounting, fixed
pre-dispatch refusal categories, and an independently verified
action-to-finding resolution count. These remain aggregate counters and do not
send action, finding, resource, evidence, actor, or command identity or content.

Telemetry schema v5 adds seven fixed notification terminal-failure counters so
fleet health can distinguish authentication, rate limiting, connectivity, TLS,
configuration, destination rejection, and unknown failures. Classification is
performed locally. Raw error text and destination/provider identity are never
included in the payload.

Schema v15 adds an eighth
fixed notification terminal-failure counter for destination server-side or
temporary failures: HTTP 5xx responses, the temporary HTTP 423 Locked and 425
Too Early responses, and transient SMTP 4xx replies. From v15 onward,
new terminal failures enter `notification_failures_rejected_7d` only for HTTP
4xx destination or payload rejections. Locally retained v5-v14 rows may still
include HTTP 5xx responses for up to seven days after upgrade. First-heartbeat
rolling counters therefore remain baseline-only. The new counter remains an
aggregate count and adds no destination, provider, response, or error content.

Telemetry schema v13 adds a direct local UI/API service observation. Pulse
checks its own bound listener, `/api/health`, the UI document, and the local
frontend assets referenced by that document. It retains only the current and
immediately previous normalized release observation, so a version-change
cohort can compare before and after health without attributing rolling update
or usage counters to the new release. Listener, startup, runtime, API, UI, and
asset failures collapse into fixed categories. Addresses, URLs, IP addresses,
asset names, response bodies, and raw errors are neither sent nor stored.

Telemetry schema v14 adds the alert-quality aggregates listed above. The
sender folds identities and lifecycle transitions locally, then sends counts
only. Automatic versus operator resolution is deliberately absent because the
canonical alert lifecycle records recovery evidence but has no operator-resolve
action or resolution-actor provenance. Maintenance suppression effectiveness
is also absent because intent policies can suppress a candidate before an alert
occurrence exists, leaving no trustworthy fired-alert denominator. Detected
flapping episodes are not reported because their diagnostic event path may be
dropped under pressure. Configuration adoption is reported instead.

The current telemetry contract is schema version 28. Schema v16 adds four
workload-history adoption counts. The browser
sends only one closed milestone name to the local Pulse server and deduplicates
each milestone once per browser session. Pulse stores bounded UTC-day counts
locally and includes only their rolling 30-day totals in the existing heartbeat
and initialized failure reports. There is no browser identifier, raw event
stream, guest identity, selected range, cursor coordinate, value, route, or
interaction timing.

Schema v24 adds three infrastructure map counts in the same way: browser
sessions that opened the map, sessions that saved it as an image, and sessions
that saved it with names hidden. The browser sends one
closed milestone name to the local Pulse server, once per session. The map
image is built and saved in the browser. No resource, name, address, network,
port or image leaves the browser for this count, and none is stored in the
local tally.

Schema v26 adds an availability flag and four bounded distinct-day counts
(0 to 30 UTC days) for external live `GET /api/agent/topology` reads where the
server's `ResponseWriter` accepted the complete `200 OK` body while the request
context remained active and telemetry is enabled (requests while telemetry is
disabled or canceled at or before the post-write check are excluded): total
topology read days, CLI-tagged days, MCP-tagged days, and anonymized read days.
CLI and MCP counts measure server reads tagged by the caller via
`X-Pulse-Agent-Surface` (`pulse_cli` or `pulse_mcp`). Older CLI builds without
that header still count under total read days and (when `--anonymize` is used)
anonymized days, lacking only CLI surface attribution, and the server cannot
verify which client executable ran or whether the client consumed the response.
Markers are stored locally in a dedicated root tally file
(`infrastructure_map_topology_tally.json`, separate from the v24 browser tally)
for valid `monitoring:read` API tokens when monitor and registry provenance are
affirmatively verified as live (excluding mock-mode, transitioning,
unverified-provenance, or unresolved-monitor snapshots and first-party browser
requests detected by `Sec-Fetch-Site`, trusted same-origin `Origin`/`Referer`,
or the `X-Requested-With` fallback heuristic when no origin metadata is
present), deduplicated to one mark per UTC day, and never include nodes, edges,
hostnames, addresses, filters, or tokens. If pre-write consent sampling times
out before consent is established, that individual read is omitted without
writing a loss watermark to disk. Writable startup (or opting back into telemetry) initializes an empty v1
tally file when telemetry is enabled and none exists yet. Opted-out
installations do not write topology tally files.
`infrastructure_map_topology_telemetry_available` is `true` only when root
persistence is configured, background startup tally initialization has
completed, `infrastructure_map_topology_tally.json` exists and passes strict v1
validation, the optional sibling
`infrastructure_map_topology_tally.degraded.json` sidecar is either absent
(healthy) or passes strict validation, no transient condition is active
(startup initialization still pending, an in-flight marker write, or snapshot
lock contention), no dated loss evidence is recorded on or after the start of
the 30-day window (an unrecovered marker write failure, a bounded
consent-sampling or async-recorder timeout or saturation loss watermark, a
detected runtime tally deletion, or an observed restore of a valid older
tally), and the requested 30-day window does not start before the tally's
recorded pruning boundary (`pruned_before`, for example after retention pruning
and a backward clock jump). Transient conditions clear as soon as the
in-flight operation finishes, storage or validation faults (such as a missing
or corrupt primary tally or a corrupt degraded sidecar) stay `false` until
repaired, a backward clock jump before `pruned_before` clears as soon as the
system clock is corrected (including across restarts), and dated loss
watermarks persist across restarts until the affected days age out of the
30-day window. When any of those conditions prevents reliable 30-day coverage,
`infrastructure_map_topology_telemetry_available` is reported as `false` with
zero
counts (for example on a read-only config volume where no valid tally file
already exists or once a required marker write fails, if the tally file is
missing, unreadable, empty, or structurally invalid, which is preserved
untouched on disk, after an unrecovered write failure or detected runtime tally
deletion until the affected days leave the 30-day window even after startup
recreates an empty tally, or when a backward clock jump asks for a window that
starts before `pruned_before`). Two storage limits remain: Settings preview stays strictly read-only (zero-write)
and reports unavailable if it sees a missing tally without writing a marker, so
durable loss tracking across a restart requires observation by a consented
writable path (if the tally file is deleted externally and goes unobserved by
any consented writable path before startup initialization, startup recreates an
empty tally and cannot distinguish that from a fresh or newly upgraded install),
and if storage rejects every write (including the sibling failure marker) before
a restart, in-memory failure state does not survive that restart. Measurement begins on
upgrade to a schema v26 build, so an initial zero does not establish 30 days of
non-use.

Schema v27 adds one count in the same way as the map's: browser sessions that
opened the Summary page. The browser sends the word `open` to the local Pulse
server, once per session. Nothing the page lists leaves the browser for this
count.

Schema v28 adds one content-free count: enabled push availability checks that
received a ping (up, start, or fail) in the last 30 days. It reads existing
local check state without sending check names, schedules, tokens, addresses, or
messages, and stays `0` in builds that do not offer push checks yet.

Schema v20 adds the reporting fields listed above. Counters cover the current
UTC day and previous 29 UTC days and travel only in the existing outbound
telemetry payload (startup/daily heartbeats and any initialized startup/runtime
failure summary) when usage statistics are enabled. There is no extra remote
event stream. Generated reports and delivery outcomes count separate attempts. A
successful period requires a saved schedule's final successful state to be
persisted. Repeat use requires another distinct reporting window for that same
saved schedule within 90 days. Retries and reruns of the same window do not
qualify, and monthly schedules can qualify after more than 30 days.
The per-kind active-day counters also cover repeat manual use: successful
downloads or scheduled generations on different UTC days, with each day counted
once regardless of same-day attempts.

Pulse retains daily aggregate counts and opaque SHA-256 schedule/period markers
locally, using the existing configuration encryption boundary when configured.
Markers expire after 90 days and never leave the installation. Only the listed
scalar counters, availability flag and elapsed observation days are sent. No
report contents, names, recipients, resource identifiers, organization identifiers,
schedule identifiers, period markers, reporting ranges, raw errors or run times
are transmitted. Local tally errors never stop report delivery. A missing or
unreadable tally is unmeasured, rather than evidence of no use. SMTP acceptance
is not proof that an email reached an inbox. These aggregate installation-level
signals cannot establish how many paying customers use reporting or what they
would pay for it. Pricing, license checks, customer entitlements, existing
opt-out controls and receiver retention are unchanged.

Schema v17 adds four closed Patrol posture fields and thirteen outcome counts.
The provider class says only how the Patrol model is reached (local,
bring-your-own-key cloud, CLI subscription, the retired hosted route, or none).
It is derived locally from the configured route and never carries the
provider, model name, endpoint, or account. The autonomy level is the
effective mode Pulse enforces. The two token fields are coarse buckets of the
existing local usage ledger, so exact token counts, prices, providers, and
models stay on the install. The outcome counts partition the findings already
counted as investigated. No finding, resource, session, or action identity is
added.

Schema v18 adds three update-discovery fields. The update channel is the
channel the install follows (stable or preview), and the check outcome is one
fixed category for the most recent update check on that channel, with a single
flag for whether it offered a newer release. They exist because a failed check
never shows up in the update counters, which only see updates that were
applied. No version, release URL, response, or error text is sent.

Schema v19 adds `successful_history_reads_over_7d_30d`. The server counts
successfully written metric-history and chart responses containing a metric
point older than seven days. Selecting a long range alone does not count.
Empty results, denied requests, failed writes and mock data do not count.
Pulse retains bounded UTC-day totals locally and sends only their rolling
30-day sum, including the UTC day containing the cutoff. The day buckets
are not exported. Requests and auto-refreshes count as reads, not people
or proof of a human viewing a chart.

No customer identity, request URL, selected range, metric timestamp, metric
value or infrastructure identifier is retained in this tally or sent. Older
schemas cannot report this signal. Measurement starts after upgrading, so
historical use cannot be reconstructed and an initial zero does not represent
a full 30-day observation. Telemetry opt-out, installation-ID rotation,
account-linking restrictions and 90-day receiver retention are unchanged.

#### Server-side handling and retention

- Telemetry pings are stored on the Pulse license server only for aggregate install/use analysis.
- The license server stores only the same coarse telemetry fields listed above. It does not expand them into exact commercial tiers, exact API-token counts, prompts, chat messages, command text, action output, token values, or resource identifiers.
- Pulse may derive aggregate Pulse Intelligence adoption reports from those same rows, including whether an install reached Patrol issue activity, Patrol resolution, Assistant, direct external-agent, or MCP collaboration, Patrol mode starter use, paid Patrol mode cohorts, governed-action activity, approved or rejected action decisions, approved action success, completed Patrol control work, recent retention, and observed free-to-paid movement within the source window. Those reports do not add prompts, findings, resource identifiers, tool names, tool inputs, tool outputs, command payloads, action outputs, account links, or exact commercial tiers.
- Aggregate reports preserve the closed deployment-method buckets, but treat them as best-effort current-runtime evidence. In particular, `container_other` and `binary_other` are unknown fallbacks for many upgraded installs, not precise original installation provenance.
- Aggregate reports describe the known-age bucket as time since Pulse first created the schema-v2 lifecycle record. It is only a lower bound for an upgraded install and must not be presented as original installation age.
- Aggregate release-health reports use the direct schema-v13 current and immediately previous observations. They do not infer new-release health from rolling update, feature, alert, or action counters.
- Aggregate alert-quality release comparisons require schema v14 on both cohorts, compare rolling counters only between consecutive same-version heartbeats, and stratify cohort exposure by known-age and heartbeat-count buckets. A first heartbeat is baseline-only, and cohorts with materially different exposure are not presented as like-for-like outcomes.
- External-agent/MCP activity is stored only as a coarse adapter-origin flag, capability-class counters (context, event stream, provisioning, operator state, findings, and action requests), distinct history-read days, and topology read-day availability plus distinct topology read days (total, caller-tagged CLI/MCP, and anonymized).
- The receiver stores only fields in its versioned telemetry allowlist. A cross-repository parity check prevents client fields from being silently dropped and prevents the storage contract from growing beyond the disclosed payload.
- Telemetry rows older than **90 days** are purged automatically.
- The license server uses request IP addresses transiently for abuse/rate limiting, but it does **not** store IP addresses in telemetry rows.

#### What is NOT sent

- No IP addresses are included in the telemetry payload or stored in telemetry rows
- No hostnames, node names, VM names, or any infrastructure identifiers
- No URLs, filesystem paths, locale, raw browser events, or event-level clickstream
- No Proxmox credentials, API tokens, or passwords
- No alert content, AI prompts, chat messages, tool names, tool inputs, tool outputs, command text, action output, or token values
- No names, email addresses, account identifiers, or other intentionally identifying personal content

#### What it is not used for

- It is not sold, licensed, or shared with anyone else. Pulse's maintainer is the only reader, and the only destination is Pulse's own license server.
- It is not used for advertising, marketing, or outreach of any kind. Nothing in it can address you.
- It is not linked to a Pulse account, license key, purchase, or email address. The license server never joins telemetry rows to those records.
- It is not used to single out an install. Reads are aggregate, and the install ID rotates every 30 days.
- It is not kept: rows are deleted after 90 days.

If any of this ever changes, that is a change in kind under **Payload changes** above and comes with an in-app notice before it takes effect.

#### Install ID rotation

The telemetry install ID is pseudonymous, is not tied to a Pulse account, and rotates automatically every 30 days.
Pulse keeps it only to avoid treating every startup ping as a brand-new install
while still limiting long-term linkage from one heartbeat window to the next.
Operators can also rotate it immediately from **Settings → System → General → Reset ID**.

Pulse separately keeps three coarse lifecycle values on the local instance: the
first v2 observation time, the first monitored-resource milestone time, and the
highest activation stage reached. This local state contains no user, account,
resource, URL, or content identifiers. It exists so daily pings can report
buckets instead of exporting a sequence of setup events.

#### Payload changes

Every change to the payload bumps the schema version, is listed here with its date, and appears in the release notes of the first release that carries it. Pulse does not interrupt existing installations with an in-app notice for a new counter inside an already-disclosed category. **Preview payload** in Settings always shows the exact current contract. An in-app notice is reserved for a change in kind: a new identifier, a new class of data, or a change to retention or handling.

| Schema | Date | Change |
|--------|------|--------|
| 28 | 2026-12-26 | One content-free count: enabled push availability checks that received a ping in the last 30 days |
| 27 | 2026-12-23 | One content-free count: browser sessions that opened the Summary page |
| 26 | 2026-11-30 | Availability flag and four content-free 30-day distinct UTC day counters (0 to 30) for external live `GET /api/agent/topology` reads: total, caller-tagged CLI, caller-tagged MCP, and anonymized (schema 25 skipped to avoid colliding with unmerged feature branches) |
| 24 | 2026-11-18 | Three content-free infrastructure map counters: sessions that opened the map, sessions that saved an image, and sessions that saved one with names hidden |
| 23 | 2026-11-17 | Independent closed-investigation-run outcomes, fixed handoff reasons and explicit observation coverage. No customer content or new outbound identifiers |
| 22 | 2026-11-14 | Counts of agent hosts with commands on and Docker hosts with failure logs on. Never which hosts |
| 21 | 2026-10-29 | Content-free count of distinct days on which an external agent or MCP client successfully read change or metric history |
| 20 | 2026-10-17 | Content-free aggregate report generation, delivery outcomes, source-data states and distinct-period repeat use, with measurement availability and elapsed observation days |
| 19 | 2026-10-16 | Content-free rolling count of successful metric-history responses that return data older than seven days |
| 18 | 2026-09-27 | Effective update channel, closed outcome of the last update check on that channel, and whether it offered a newer release |
| 17 | 2026-09-02 | Closed Patrol provider class, effective Patrol autonomy level, coarse 30-day Patrol token buckets, and per-outcome investigation counts |
| 16 | 2026-08-30 | Four content-free workload-history adoption counters, each counted at most once per browser session |
| 15 | 2026-08-29 | Notification destination HTTP 5xx failures separated from rejected HTTP 4xx responses |
| 14 | 2026-08-29 | Identity-free alert quality outcomes in closed severity, age, and resolution-time buckets, with tenant denominators |
| 13 | 2026-08-29 | Local UI/API service observation plus the immediately previous release observation |
| 12 | 2026-08-27 | Patrol-origin action funnel counters |
| 11 | 2026-08-24 | Node connection test attempt and failure counts |
| 10 | 2026-08-21 | Patrol runtime blocked cause, from a fixed category list |
| 9 | 2026-08-19 | Refusals with no machine reason code separated from refusals with an unrecognised code |
| 8 | 2026-08-13 | Agent-side pre-mutation refusals split into target-change, prerequisite, and invalid-contract categories |
| 7 | 2026-08-05 | `audit_reads_30d` replaces `audit_logging_persistent` and `audit_events_30d` |
| 6 | 2026-08-05 | Licensed-feature adoption counts. The never-populated Patrol autofix counter removed |
| 5 | 2026-07-29 | Bounded, content-free notification failure classes |
| 4 | 2026-07-27 | Complete approved-action outcome accounting, fixed pre-dispatch refusal categories, and verified finding-resolution linkage |
| 3 | 2026-07-23 | `notification_failures_7d` becomes a terminal-delivery count |
| 2 | 2026-07-23 | Coarse deployment, lifecycle, and estate-size buckets plus aggregate alert and notification outcome signals |

#### Source code

The telemetry implementation is in `internal/telemetry/telemetry.go` in the public source repository. You can read the `Ping` struct to see every field that is transmitted.

## No Third-Party Analytics

- There is no third-party analytics SDK in the frontend.
- Telemetry pings go only to the Pulse license server (`license.pulserelay.pro`), not to any third-party service.

## Update checks

Release builds check for a new version shortly after every start and then about every hour. They ask GitHub for release information, and Pulse Pro builds also ask the Pulse license server. This is separate from usage telemetry, and turning off automatic updates does not stop it.

## Container image checks

Pulse agents that monitor Docker or Podman look for newer images about every 6 hours by default. The agent, not the Pulse server, asks each image's registry, such as Docker Hub or GHCR. The registry sees the image name, the tag and the agent host's IP address. To stop these checks, set `PULSE_DISABLE_DOCKER_UPDATE_CHECKS=true` on the agent. See [Disabling Update Features](DOCKER.md#disabling-update-features).

## Licence checks

An instance with an activated licence contacts the Pulse license server (`license.pulserelay.pro`). This is separate from usage telemetry, and turning telemetry off does not stop it.

- **Activation** sends your activation key or older licence key, the server's hostname, a random ID for this instance, and the Pulse version and build.
- **Renewal and status checks** send the installation's ID and access token, the instance ID, the current licence grant's ID and version, and the Pulse version and build. By default, renewal runs about every 6 hours and the status check about every 5 minutes. The license server can change both intervals.

## Optional Outbound Connections (Explicitly Enabled)

Pulse can make outbound connections when you enable specific features:

- **AI providers**: when AI features run, Pulse sends provider-bound monitoring
  and investigation context to the configured endpoint. **BYOK is not local-only
  processing.** See [AI provider data](#ai-provider-data) and the
  [AI privacy guide](AI.md#privacy).
- **AI model lists**: when Pulse lists models from a hosted AI provider, it can also download the public model catalogue from `https://models.dev/api.json`. The request contains no monitoring data.
- **Relay / Pulse Mobile**: when Pulse Mobile connections are on, Pulse connects to the configured relay endpoint so paired Pulse Mobile devices can reach this instance and receive push notifications. Relay does not provide remote access to the web UI. See **Settings → Security → Pulse Mobile**. Pulse Mobile is being retired on 31 March 2027.

### AI provider data

A hosted model can receive resource names and addresses, monitoring state,
relationships, notes, findings and tool results used in a run. Non-local hosted
providers receive this context directly from your self-managed Pulse instance. AI prompts do not transit Pulse infrastructure. BYOK supplies your credentials,
not a local-processing or provider-retention guarantee. Review your provider's
retention and training policies. For local processing, verify that the chosen
endpoint runs within your trusted network and does not forward requests elsewhere.

Before non-local model requests leave the instance, Pulse applies secret
filtering and resource-policy handling. Local-only resource details are omitted
from detailed prompt sections or replaced with policy-safe summaries, and known
restricted resource identifiers are redacted in provider-bound context.
**Internal and Sensitive resources can still be shared with a hosted model.**
These safeguards do not make every free-form note or tool result anonymous.

Context can include active Patrol objective briefs and their optional operator
context when they apply to a run. Retained objective text and observer artifacts
are encrypted at rest in the local organisation data directory, and objective text
is not included in Pulse usage telemetry. A provider may return a model-authored
observer proposal for an uncovered objective. Pulse encrypts that artifact with
the retained objective, excludes it from public objective reads and later prompt
seeds, and does not include its content in usage telemetry or audit messages.
Saving an objective by itself does not call a model.

Turning off **Outbound usage telemetry** does not stop AI provider requests or
delete locally retained AI history. Local inference also does not disable the
other outbound connections above. See [AI privacy](AI.md#privacy), including the
separate data flow of external MCP clients, before enabling model-backed work.

### Independent investigation measurements (schema v23)

The schema-v17 investigation counts describe surviving findings investigated
within the window, not every investigation run. Resolved findings can be
removed after 24 hours, so those legacy fields must not be used as an
investigation success rate or combined with the independent run denominator.

Schema v23 starts a separate observation window on upgrade. A private local
ledger retains one record per closed run for 30 days, independently of finding
or conversation cleanup. It contains only a SHA-256 tenant/run deduplication
key, completion time, fixed outcome and fixed handoff category. Keys and times
stay local. A later action approval, rejection, expiry or verification updates
the same run, without extending its original measurement window. Each distinct
retry is a distinct run. No pre-upgrade history is reconstructed from capped
session history. Startup replays only post-observation retained sessions to
recover a close interrupted before its measurement write.

Only aggregate counts, availability and elapsed observation days leave the
installation. Outcomes partition the run count. Handoff categories partition
needs-attention and cannot-fix outcomes. Human decision, missing evidence and
unsupported remediation are model-reported classifications. Commands disabled,
guest actions unavailable, action expiry and planning continuation failure are
runtime facts when known. Otherwise the category is unspecified. These labels
are measurements, never permission or an assessment of diagnostic correctness.
Missing, corrupt or failed ledger reads/writes are unmeasured. Coverage begins
at zero elapsed days, remains partial until 30 days, and does not prove uptime.
No summary, narrative reason, finding/resource/session/tenant/action identity,
command, log, evidence, model name, endpoint or credential is exported.
