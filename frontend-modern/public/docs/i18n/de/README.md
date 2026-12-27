# Pulse Einstieg auf Deutsch

Diese Seite ist der deutschsprachige Einstieg für Installation, erste Anmeldung
und Planwahl. Die vollständige, kanonische Dokumentation bleibt in der
englischen Dokumentation unter [docs/README.md](../../README.md). Befehle,
Image-Namen, Konfigurationsschlüssel, Aktivierungsschlüssel und UI-Pfade bleiben
absichtlich unverändert.

## Was ist Pulse?

Pulse ist ein Monitoring-Arbeitsbereich für Proxmox, Docker, Kubernetes,
TrueNAS und verwandte Infrastruktur, selbst gehostet oder gehostet über
**Pulse Cloud**. Community deckt das Kernmonitoring, 90 Tage Verlauf, SSO und
Pulse Patrol im Watch-only-Modus mit eigenem Anbieter oder lokalem Modell
kostenlos ab. Pro ergänzt Patrol-Ursachenanalyse, sichere
Remediation-Workflows, RBAC (bis zu 3 Team-Plätze), Audit Logging, Reporting
und zentrale Agent-Profile. Business enthält alle Pro-Funktionen ohne
Sitzplatzbegrenzung für Teams sowie eigenes Branding für Anwendung und
PDF-Berichte. Für Dienstleister bietet **MSP** isolierte Kunden-Workspaces
sowohl selbst gehostet als auch verwaltet über **Pulse Cloud hosted MSP**
([MSP-Leitfaden](../../MSP.md)).

Relay wird nicht mehr verkauft. Bestehende Relay-Abonnenten erhalten
Pro-Funktionen zum bisherigen Preis, solange ihr Abonnement weiterläuft.
Bereits gekoppelte Telefone funktionieren bis zum **31. März 2027** weiter.
Relay verbindet Pulse mit der App, nicht mit der Weboberfläche. Für den
Remote-Zugriff auf die Weboberfläche nutze ein eigenes VPN oder einen Tunnel.
Für Warnmeldungen auf dem Telefon füge ein Ziel für ntfy, Gotify oder Pushover
hinzu und öffne Pulse im Browser deines Telefons.

## Bezahlte Relay-, Pro-, Business-, MSP- und Legacy-Kunden

GitHub-Release-Assets und das öffentliche Docker-Image `rcourtman/pulse` sind
Community-Builds. Aktiviere deinen Lizenzschlüssel unter
**Settings → System → Plans & Billing** (**Plan** → **Enter a license key**), um Pro-, Business- oder MSP-Funktionen freizuschalten.

Diese Community-Builds enthalten nicht die privaten Pulse-Pro-Runtime-Hooks
für Audit Log, Audit Webhooks, RBAC und governed remediation. Nach der
Aktivierung zeigen geeignete systemd- und Proxmox-LXC-Installationen unter
**Settings → System → Plans & Billing** die Karte **Switch this install to Pulse
Pro** (**Switch to Pulse Pro**) für den signierten In-Place-Wechsel.
Docker-Installationen erhalten unter **Switch this container to Pulse Pro**
eine geführte Befehlsfolge: zuerst an der privaten Pro-Registry anmelden, dann
das Digest-gepinnte `PULSE_IMAGE` in der `.env`-Datei neben `docker-compose.yml`
speichern (damit ein späteres `docker compose up -d` nicht auf Community
zurückfällt), anschließend das Image ziehen und den Container neu erstellen.
Preview-Installationen (`beta`/`rc`) lösen dabei automatisch den passenden
Pulse-Pro-Preview-Kanal (`rc`) auf. Details stehen unter
[Switching from Community to the Pulse Pro Runtime](../../AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime).
Für den manuellen Download verwende
<https://pulserelay.pro/download.html> mit einem **v6 activation key**. Ein v6
activation key beginnt mit `ppk_live_`. Ein v5- oder Legacy-Lizenzschlüssel ist
kein `ppk_live_` activation key und funktioniert auf dieser Download-Seite nicht.

## Schnellstart: Proxmox LXC

Wenn du Proxmox VE verwendest, ist der offizielle LXC-Installer der
Pulse-native Einstieg. Er installiert den Pulse-Server. Führe diesen Block als
root in der Shell deines Proxmox-Hosts aus: Er prüft die signierte Installer-Datei und startet erst
dann den Installer:

```bash
export PULSE_VERSION=v6.11.1
curl -fsSLO "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh" &&
curl -fsSLO "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh.sshsig" &&
ssh-keygen -Y verify \
  -f <(printf '%s\n' 'pulse-installer namespaces="pulse-install" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer') \
  -I pulse-installer \
  -n pulse-install \
  -s install.sh.sshsig < install.sh &&
bash install.sh --version "${PULSE_VERSION}"
```

Füge den gesamten Block ein: Schlägt ein Download oder die Signaturprüfung fehl,
wird der Installer nicht ausgeführt. Führe den letzten Befehl nicht separat aus,
um einen Fehler zu umgehen.

Agent-Installationen und v5-zu-v6-Agent-Upgrades verwenden den Befehl, den
Pulse unter **Settings → Infrastructure → Install on a host** erzeugt. Dieser
Befehl wird von deinem Pulse-Server über `/install.sh` bereitgestellt.

## Schnellstart: Docker

Für Container-Umgebungen oder Tests kannst du Pulse direkt mit Docker starten:

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.11.1
```

Weiter geht es mit der [ersten Anmeldung](#erste-anmeldung).

Für Docker Compose kann dieselbe Compose-Datei Community- und private Pro-Images
verwenden, wenn sie die `PULSE_IMAGE`-Variable nutzt:

```yaml
services:
  pulse:
    image: ${PULSE_IMAGE:-rcourtman/pulse:v6.11.1}
    container_name: pulse
    restart: unless-stopped
    ports:
      - "7655:7655"
    volumes:
      - pulse_data:/data
    environment:
      - PULSE_DEPLOYMENT_METHOD=docker_compose

volumes:
  pulse_data:
```

Lass `PULSE_AUTH_USER` und `PULSE_AUTH_PASS` bei einer neuen Installation
ungesetzt und richte den Zugang beim ersten Anmelden mit dem Bootstrap-Token
ein. Verwende kein gemeinsames Beispielpasswort. Für automatisierte Einrichtung
nutze eine private, vom Deployment verwaltete Zugangsdatenquelle; siehe
[Configuration](../../CONFIGURATION.md#private-docker-authentication-file).
Passwörter gehören nicht in Befehlsargumente oder eine geteilte Compose-Datei.
Ein Docker-Administrator kann Zugangsdaten in der Container-Umgebung weiterhin
lesen, auch wenn Pulse sie für die Anmeldung hasht.

## Erste Anmeldung

Beim ersten Start musst du ein **Bootstrap Token** abrufen und damit den
Admin-Account erstellen.

| Plattform | Befehl |
|---|---|
| Docker | `docker exec pulse /app/pulse bootstrap-token` |
| Kubernetes | `kubectl exec -it <pod> -- /app/pulse bootstrap-token` |
| Systemd | `sudo pulse bootstrap-token` |
| Proxmox LXC (auf dem Proxmox-Host) | `pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token` |

Ist Pulse in Kubernetes im Namespace `pulse` installiert, ergänze `-n pulse` nach
`kubectl`. Den Pod-Namen zeigt `kubectl -n pulse get pods`. In Docker-Oberflächen
wie Unraid, Portainer oder TrueNAS öffne die Konsole des Pulse-Containers und
führe dort `/app/pulse bootstrap-token` aus.

Füge den Token-String ein, den der Befehl ausgibt. Füge nicht direkt den Inhalt
der Datei `.bootstrap_token` ein. In v6 kann diese Datei einen verschlüsselten
JSON-Snapshot enthalten, nicht den verwendbaren Setup-Token.

1. Öffne `http://<your-ip>:7655`. Bei Proxmox LXC ist das die Adresse des
   Containers, nicht die des Proxmox-Hosts. Für Kubernetes ohne Ingress siehe den
   [Installation Guide](../../INSTALL.md#step-2-create-admin-account).
2. Füge das **Bootstrap Token** ein und bestätige es.
3. Erstelle den Admin-Account: Lass ein Passwort erzeugen oder wähle ein eigenes
   mit mindestens 12 Zeichen.
4. Speichere Benutzername, Passwort und Admin-API-Token. Pulse zeigt sie nur
   einmal. Das Token hat vollen Administratorzugriff. Verwende es nicht für Agenten.
5. Verbinde dein erstes System unter **Settings → Infrastructure**.
6. Richte unter **Alerts** ein Ziel ein und schalte die Zustellung ein. **Eine
   neue Installation verschickt vorher keine Benachrichtigungen.**
7. Öffne **Settings → Infrastructure → Install on a host**, wenn du den
   unified agent auf Hosts installieren möchtest.

Für Proxmox solltest du mit API-only Monitoring starten, wenn Inventar,
Node-Status, VM-/Container-Status und Storage-Metriken ausreichen. Agenten sind
für inside-guest Docker/Podman-Sichtbarkeit, Host-SMART-/Temperaturdaten,
lokale ZFS-/Ceph-/mdadm-Details oder andere Telemetrie nötig, die lokalen
Host-Zugriff braucht.

### Proxmox: Sicherheit bei Backups

**API-only bedeutet nicht ohne Gastagent.** Abfragen von VM-Dateisystemen und
Arbeitsspeicher über den QEMU Guest Agent können denselben Kanal wie Backups mit
Dateisystem-Freeze nutzen. Nur Leserechte zu haben, beweist keine Backup-Sicherheit.
Während Backup, Freeze/Thaw oder einer Störung eines nicht reagierenden Gasts
keine zusätzlichen Rechte vergeben, Agenten installieren oder neu starten und
keine manuellen Gastagent-Abfragen senden.

Für betroffene Installationen gilt die englische
[Backup-Sicherheitsvorkehrung](../../VM_DISK_MONITORING.md#backup-safety) **vor
einem geplanten Backup mit Dateisystem-Freeze**. Sie berücksichtigt den
Pulse-Server und automatische Updater, nicht nur den Gastagenten. Sie ist keine
Wiederherstellungsanleitung für einen laufenden Vorfall. Das Stoppen von Pulse
bricht bereits gesendete Gastagent-Aufrufe nicht ab. **Während Pulse gestoppt
ist, stehen Monitoring und Warnmeldungen nicht zur Verfügung**; unabhängige
Überwachung vorsehen.

Ein Backup-Ergebnis **OK** beweist nicht, dass der Gast wieder aufgetaut ist.
Pulse pausiert lassen, bis das Backup beendet ist und unabhängige Prüfungen
**nach dessen Ende**, ohne Pulse oder QEMU Guest Agent, alle drei Punkte bestätigen:

1. Die Dateisysteme sind wieder aufgetaut.
2. Frische, erfolgreiche Schreibvorgänge der Workloads auf **jedem vom Backup erfassten Dateisystem**.
3. Die Workloads funktionieren.

Fehlt eine Prüfung oder schlägt sie fehl, die Pause beibehalten und das
Wiederherstellungsverfahren der Plattform verwenden. Eine Konsolenverbindung
oder ein erfolgreicher Lesezugriff genügt nicht. Erst nach allen Prüfungen nur
die Dienste und Timer wiederherstellen, die **vor der Pause aktiv waren**;
unbekannte vorherige Zustände sind keine Erlaubnis zum Starten. Keine Backup-Sperren
löschen oder Freeze deaktivieren, um ein Monitoringproblem zu testen.

## Wo geht es weiter?

- [Installation Guide](../../INSTALL.md) für vollständige Installationspfade.
- [Configuration](../../CONFIGURATION.md) für Authentifizierung,
  Benachrichtigungen und Systemeinstellungen.
- [Troubleshooting](../../TROUBLESHOOTING.md) für Logs und häufige Probleme,
  einschließlich [Stalled dashboard or stale readings](../../TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled),
  [Platform stale-reading banners](../../UNIFIED_RESOURCES.md#platform-stale-reading-banners),
  [Saved settings access](../../TROUBLESHOOTING.md#signed-in-but-saved-infrastructure-settings-are-unavailable),
  [Agent reinstall token conflict](../../UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked),
  [Un-muting a PBS server](../../PBS.md#un-muting-an-api-only-pbs-server),
  [Missing TrueNAS readings](../../TRUENAS.md#stale-truenas-data)
  und [Missing alert notifications](../../TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).
- [Agent Security](../../AGENT_SECURITY.md) für Agent-Rechte,
  Proxmox-API-only-Optionen und Signaturprüfung.
- [Plans and entitlements](../../PULSE_PRO.md) für Community, Pro, Business,
  Relay, Cloud und MSP ([MSP-Leitfaden](../../MSP.md)).
