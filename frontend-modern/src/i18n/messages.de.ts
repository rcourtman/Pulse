import type { I18nCatalog } from './messages';

export const DE_MESSAGE_OVERRIDES = {
  'pricing.handoff.description.afterLink': '.',
  'pricing.handoff.description.beforeLink': 'Wenn die Weiterleitung nicht automatisch startet,',
  'pricing.handoff.link.publicPricing': 'weiter zur öffentlichen Preisseite',
  'pricing.handoff.link.pulseAccount': 'weiter zu Pulse Account',
  'pricing.handoff.title.publicPricing': 'Weiterleitung zu den Preisen',
  'pricing.handoff.title.pulseAccount': 'Weiterleitung zu Pulse Account',
  'alerts.activation.switchLabel': 'Benachrichtigungen senden',
  'alerts.activation.toast.activated':
    'Benachrichtigungen aktiviert. Sie erhalten jetzt Hinweise, wenn Probleme erkannt werden.',
  'alerts.activation.toast.activateFailed':
    'Benachrichtigungen konnten nicht aktiviert werden. Bitte versuchen Sie es erneut.',
  'alerts.activation.toast.deactivated':
    'Benachrichtigungen pausiert. Pulse erkennt und zeigt aktive Warnmeldungen weiterhin an.',
  'alerts.activation.toast.deactivateFailed':
    'Benachrichtigungen konnten nicht pausiert werden. Bitte versuchen Sie es erneut.',
  'alerts.investigate.failed': 'Patrol-Prüfung konnte nicht gestartet werden',
  'alerts.investigate.iconLabel': 'Patrol {alertType} auf {resourceName} untersuchen lassen',
  'alerts.investigate.iconLabelAt':
    'Patrol {alertType} auf {resourceName} ({startedAt}) untersuchen lassen',
  'alerts.investigate.label': 'Patrol ermitteln lassen',
  'alerts.investigate.title': 'Patrol diese Warnmeldung untersuchen lassen',
  'alerts.investigate.triggered':
    'Patrol untersucht {resourceName}. Ergebnisse erscheinen auf der Patrol-Seite.',
  'alerts.nav.ariaLabel': 'Warnmeldungsnavigation',
  'alerts.nav.collapseSidebar': 'Seitenleiste einklappen',
  'alerts.nav.expandSidebar': 'Seitenleiste ausklappen',
  'alerts.nav.title': 'Warnmeldungen',
  'alerts.overview.action.acknowledge': 'Bestätigen',
  'alerts.overview.action.acknowledgeAll': 'Alle bestätigen ({count})',
  'alerts.overview.action.acknowledging': 'Wird bestätigt...',
  'alerts.overview.action.cancel': 'Abbrechen',
  'alerts.overview.action.hideAcknowledged': 'Bestätigte ausblenden',
  'alerts.overview.action.hideTimeline': 'Zeitleiste ausblenden',
  'alerts.overview.action.moreActions': 'Mehr',
  'alerts.overview.action.lessActions': 'Weniger',
  'alerts.overview.action.processing': 'Wird verarbeitet...',
  'alerts.overview.action.resume': 'Fortsetzen',
  'alerts.overview.action.showAcknowledged': 'Bestätigte anzeigen',
  'alerts.overview.action.timeline': 'Zeitleiste',
  'alerts.overview.action.snooze': 'Zurückstellen',
  'alerts.overview.action.unacknowledge': 'Bestätigung aufheben',
  'alerts.overview.group.acknowledge': 'Alle bestätigen ({count})',
  'alerts.overview.group.hide': 'Ausblenden',
  'alerts.overview.group.linkedSignal': '+{count} verknüpftes Signal',
  'alerts.overview.group.linkedSignals': '+{count} verknüpfte Signale',
  'alerts.overview.group.pmgGateway': 'Gesamtes Gateway',
  'alerts.overview.group.pmgNode': 'Knotenspezifisch',
  'alerts.overview.group.related': '+{count} zugehörig',
  'alerts.overview.synthesis.title.supported': 'Gestützte Infrastrukturursache',
  'alerts.overview.synthesis.title.observationSet': 'Zusammenhängende Beobachtungen',
  'alerts.overview.synthesis.failure.runtime': 'Laufzeit',
  'alerts.overview.synthesis.failure.networkPath': 'Netzwerkpfad',
  'alerts.overview.synthesis.failure.applicationResponse': 'Anwendungsantwort',
  'alerts.overview.synthesis.failure.certificate': 'Zertifikat',
  'alerts.overview.synthesis.failure.dependency': 'Abhängigkeit',
  'alerts.overview.synthesis.failure.evidenceCoverage': 'Evidenzabdeckung',
  'alerts.overview.synthesis.counts':
    '{affected} betroffene Ressourcen · {observations} Beobachtungen',
  'alerts.overview.synthesis.review': 'Synthese-Evidenz prüfen',
  'alerts.overview.synthesis.challenge.supported':
    'Alle verknüpften Signale unten öffnen und ihre Zeitpunkte vergleichen, bevor diese Ursache akzeptiert wird.',
  'alerts.overview.synthesis.challenge.observationSet':
    'Diese Beobachtungen hängen zusammen, aber Pulse hat keine Grundursache festgestellt.',
  'alerts.overview.acknowledgedBadge': 'Bestätigt',
  'alerts.overview.empty.description':
    'Warnmeldungen erscheinen hier, wenn Schwellwerte überschritten werden',
  'alerts.overview.empty.title': 'Keine aktiven Warnmeldungen',
  'alerts.overview.filteredEmpty.all': 'Keine aktiven Warnmeldungen',
  'alerts.overview.filteredEmpty.unacknowledged': 'Keine unbestätigten Warnmeldungen',
  'alerts.overview.hydration.pending.description':
    'Pulse bestätigt den aktuellen Vorfallstatus, bevor Entwarnung gemeldet wird.',
  'alerts.overview.hydration.pending.title': 'Aktive Warnmeldungen werden geprüft',
  'alerts.overview.hydration.retry': 'Erneut versuchen',
  'alerts.overview.hydration.unavailable.description':
    'Pulse konnte den aktuellen Vorfallstatus nicht bestätigen. Diese Seite meldet keine Entwarnung, bis Warnmeldungsdaten verfügbar sind.',
  'alerts.overview.hydration.unavailable.title':
    'Der Status aktiver Warnmeldungen ist vorübergehend nicht verfügbar',
  'alerts.overview.nodePrefix': 'auf {node}',
  'alerts.overview.notification.acknowledged': 'Warnmeldung bestätigt',
  'alerts.overview.notification.acknowledgeFailed': 'Warnmeldung konnte nicht bestätigt werden',
  'alerts.overview.notification.bulkFailure.singular':
    '{count} Warnmeldung konnte nicht bestätigt werden.',
  'alerts.overview.notification.bulkFailure.plural':
    '{count} Warnmeldungen konnten nicht bestätigt werden.',
  'alerts.overview.notification.bulkFailureGeneric': 'Warnmeldungen konnten nicht bestätigt werden',
  'alerts.overview.notification.bulkSuccess.singular': '{count} Warnmeldung bestätigt.',
  'alerts.overview.notification.bulkSuccess.plural': '{count} Warnmeldungen bestätigt.',
  'alerts.overview.notification.restored': 'Warnmeldung wiederhergestellt',
  'alerts.overview.notification.restoreFailed': 'Warnmeldung konnte nicht wiederhergestellt werden',
  'alerts.overview.notification.resumed': 'Warnmeldungen werden fortgesetzt',
  'alerts.overview.notification.resumeFailed': 'Warnmeldungen konnten nicht fortgesetzt werden',
  'alerts.overview.notification.snoozed': 'Warnmeldung zurückgestellt bis {until}',
  'alerts.overview.notification.snoozeFailed': 'Warnmeldung konnte nicht zurückgestellt werden',
  'alerts.overview.paused.description':
    'Schalten Sie Warnmeldungen ein, um die Überwachung fortzusetzen und Konfigurationstabs freizugeben',
  'alerts.overview.paused.title': 'Warnmeldungen sind pausiert',
  'alerts.overview.section.activeAlerts': 'Aktive Warnmeldungen',
  'alerts.overview.summary.warning': 'Warnung: {count}',
  'alerts.overview.summary.critical': 'Kritisch: {count}',
  'alerts.delivery.paused.title': 'Benachrichtigungen sind pausiert',
  'alerts.delivery.paused.action': 'Zustellung einschalten',
  'alerts.delivery.paused.setupLink': 'Ziele für Warnmeldungen einrichten',
  'alerts.delivery.paused.reason.detectionOff':
    'Warnmeldungen sind in der Warnkonfiguration ausgeschaltet.',
  'alerts.delivery.paused.reason.snoozed':
    'Die Zustellung von Benachrichtigungen ist zurückgestellt.',
  'alerts.delivery.paused.reason.notActivated':
    'Die Zustellung von Benachrichtigungen ist ausgeschaltet.',
  'alerts.delivery.paused.consequence.destinations':
    'Pulse erkennt weiterhin Warnmeldungen, sendet aber keine davon an die Ziele unten. Testnachrichten umgehen die Pause, ein erfolgreicher Test bedeutet also nicht, dass echte Warnmeldungen ankommen.',
  'alerts.delivery.paused.consequence.destinationsDetectionOff':
    'Solange Warnmeldungen ausgeschaltet sind, meldet Pulse keine neuen, und keine wird an die Ziele unten gesendet. Testnachrichten umgehen die Pause, ein erfolgreicher Test bedeutet also nicht, dass echte Warnmeldungen ankommen.',
  'alerts.delivery.paused.consequence.overview':
    'Pulse erkennt die Warnmeldungen unten weiterhin, aber niemand wird darüber benachrichtigt.',
  'alerts.delivery.paused.consequence.overviewDetectionOff':
    'Solange Warnmeldungen ausgeschaltet sind, meldet Pulse keine neuen, und niemand wird benachrichtigt.',
  'alerts.overview.removeDockerHost.label': 'Host entfernen',
  'alerts.overview.removeDockerHost.online':
    '{name} meldet sich wieder und wurde deshalb nicht entfernt.',
  'alerts.overview.removeDockerHost.title': '{name} aus Pulse entfernen?',
  'alerts.overview.removeDockerHost.description':
    'Für einen Host, den es nicht mehr gibt. Pulse schließt seine Warnmeldungen und entfernt ihn aus Docker. Kommt er später zurück, muss sein Agent eventuell neu installiert werden. Ist die Maschine nur ausgeschaltet, stellen Sie die Warnmeldung stattdessen zurück.',
  'alerts.overview.removeDockerHost.done': '{name} aus Pulse entfernt',
  'alerts.overview.removeDockerHost.failed': 'Der Host konnte nicht entfernt werden.',
  'alerts.overview.snooze.description':
    'Pausiert Benachrichtigungen und Eskalationen für diesen Vorfall. Überwachung und Erkennung der Behebung laufen weiter.',
  'alerts.overview.snooze.option.eightHours': 'Für 8 Stunden',
  'alerts.overview.snooze.option.oneHour': 'Für 1 Stunde',
  'alerts.overview.snooze.option.sevenDays': 'Für 7 Tage',
  'alerts.overview.snooze.option.tomorrowMorning': 'Bis morgen um 9:00',
  'alerts.overview.snooze.option.twoHours': 'Für 2 Stunden',
  'alerts.overview.snooze.title': 'Warnmeldung zurückstellen',
  'alerts.overview.snoozedBadge': 'Zurückgestellt',
  'alerts.overview.snoozedUntil': 'Zurückgestellt bis {until}',
  'alerts.overview.startedAt': 'Gestartet: {startedAt}',
  'alerts.overview.stats.acknowledged': 'Bestätigt',
  'alerts.overview.stats.triggered24h': 'Ausgelöst (24h)',
  'alerts.overview.stats.workloadOverrides': 'Workload-Ausnahmen',
  'alerts.page.actions.description':
    'Prüfen Sie Freigaben, führen Sie bereite Aktionen aus und sehen Sie, was passiert ist.',
  'alerts.page.actions.title': 'Aktionen',
  'alerts.page.default.description':
    'Prüfen Sie aktive Vorfälle, Warnungsverlauf, Schwellwerte, Benachrichtigungen und Zeitpläne.',
  'alerts.page.default.title': 'Warnmeldungen',
  'alerts.page.destinations.title': 'Benachrichtigungen',
  'alerts.page.history.description':
    'Suchen Sie frühere Warnmeldungen, prüfen Sie Vorfall-Zeitleisten und beobachten Sie Warnungshäufigkeit über Zeit.',
  'alerts.page.history.title': 'Warnungsverlauf',
  'alerts.page.overview.title': 'Warnmeldungsübersicht',
  'alerts.page.schedule.description':
    'Definieren Sie Ruhezeiten, Gruppierung, Abklingzeiten, Wiederherstellung und Eskalation für Warnmeldungen.',
  'alerts.page.schedule.title': 'Zustellplan',
  'alerts.page.thresholds.description':
    'Passen Sie Schwellwerte und gezielte Ausnahmen für Infrastruktur, Workloads und Integrationen an.',
  'alerts.page.thresholds.title': 'Warnungsschwellwerte',
  'alerts.tabs.disabledTitle':
    'Aktivieren Sie Warnmeldungen, um diese Einstellung zu konfigurieren',
  'alerts.tabs.group.configuration': 'Konfiguration',
  'alerts.tabs.group.status': 'Status',
  'alerts.tabs.destinations': 'Benachrichtigungen',
  'alerts.tabs.actions': 'Aktionen',
  'alerts.tabs.history': 'Verlauf',
  'alerts.tabs.overview': 'Übersicht',
  'alerts.tabs.schedule': 'Zeitplan',
  'alerts.tabs.thresholds': 'Schwellwerte',
  'alerts.timeline.acknowledged': 'bestätigt',
  'alerts.timeline.closedAt': 'geschlossen {closedAt}',
  'alerts.timeline.empty': 'Noch keine Zeitleistenereignisse.',
  'alerts.timeline.failure': 'Zeitleiste konnte nicht geladen werden.',
  'alerts.timeline.filterEmpty':
    'Keine Zeitleistenereignisse entsprechen den ausgewählten Filtern.',
  'alerts.timeline.filterLabel.compact': 'Filter',
  'alerts.timeline.filterLabel.panel': 'Ereignisse filtern:',
  'alerts.timeline.heading': 'Vorfall',
  'alerts.timeline.loading': 'Zeitleiste wird geladen...',
  'alerts.timeline.event.alertAcknowledged': 'Bestätigt',
  'alerts.timeline.event.alertFired': 'Ausgelöst',
  'alerts.timeline.event.alertResolved': 'Behoben',
  'alerts.timeline.event.alertUnacknowledged': 'Unbestätigt',
  'alerts.timeline.event.alertSnoozed': 'Zurückgestellt',
  'alerts.timeline.event.alertUnsnoozed': 'Fortgesetzt',
  'alerts.timeline.event.aiAnalysis': 'Patrol',
  'alerts.timeline.event.command': 'Befehl',
  'alerts.timeline.event.note': 'Notiz',
  'alerts.timeline.event.runbook': 'Runbook',
  'alerts.timeline.noteLabel': 'Vorfallsnotiz',
  'alerts.timeline.notePlaceholder': 'Notiz für diesen Vorfall hinzufügen...',
  'alerts.timeline.openedAt': 'geöffnet {openedAt}',
  'alerts.timeline.quickFilter.all': 'Alle',
  'alerts.timeline.quickFilter.none': 'Keine',
  'alerts.timeline.retry': 'Erneut versuchen',
  'alerts.timeline.saveNote': 'Notiz speichern',
  'alerts.timeline.savingNote': 'Wird gespeichert...',
  'alerts.timeline.unavailable': 'Keine Vorfall-Zeitleiste verfügbar.',
  'runtimeHome.openingWorkspace': 'Arbeitsbereich wird geöffnet...',
  'setup.completion.action.addInfrastructure': 'Infrastruktur hinzufügen',
  'setup.completion.action.copyAdminToken': 'Admin-API-Token kopieren',
  'setup.completion.action.copyPassword': 'Passwort kopieren',
  'setup.completion.action.downloadCredentials': 'Zugangsdaten herunterladen',
  'setup.completion.action.installAgent': 'Pulse Agent installieren',
  'setup.completion.action.openInfrastructure': 'Infrastruktur öffnen',
  'setup.completion.connectedSummary.singular': 'Verbunden ({count} System)',
  'setup.completion.connectedSummary.plural': 'Verbunden ({count} Systeme)',
  'setup.completion.credentials.apiTokenLabel': 'Admin-API-Token',
  'setup.completion.credentials.badge': 'Während der Einrichtung angezeigt',
  'setup.completion.credentials.continuation.empty': 'Infrastruktur hinzufügen.',
  'setup.completion.credentials.continuation.connected':
    'Infrastruktur oder Infrastruktur hinzufügen.',
  'setup.completion.credentials.description':
    'Speichern Sie Admin-Anmeldung und API-Token, bevor Sie diesen Bildschirm verlassen, und fahren Sie dann mit {destination} fort',
  'setup.completion.credentials.passwordLabel': 'Passwort',
  'setup.completion.credentials.title': 'Zugangsdaten jetzt speichern',
  'setup.completion.credentials.usernameLabel': 'Benutzername',
  'setup.completion.download.content':
    'Pulse-Zugangsdaten\n==================\nErstellt: {generatedAt}\n\nWeb-Anmeldung:\n----------\nURL: {baseUrl}\nBenutzername: {username}\nPasswort: {password}\n\nAdmin-API-Token:\n----------------\n{apiToken}\n\nInfrastruktur:\n---------------\n{infrastructureUrl}\n\nVerwenden Sie Infrastruktur hinzufügen, um eine Plattform-API, Pulse Agent oder beides\nfür das erste System auszuwählen, das Pulse überwachen soll.\n\nBewahren Sie diese Zugangsdaten sicher auf!\n',
  'setup.completion.hero.connected.description.agent':
    'Ihr Admin-Konto ist bereit und Pulse empfängt bereits Telemetrie. Öffnen Sie Infrastruktur, um das erste System zu prüfen, und kehren Sie zu Infrastruktur hinzufügen zurück, wenn Sie eine weitere Pulse Agent- oder Plattform-API-Quelle wollen.',
  'setup.completion.hero.connected.description.api':
    'Ihr Admin-Konto ist bereit und Pulse empfängt bereits Telemetrie. Öffnen Sie Infrastruktur, um das erste System zu prüfen, und kehren Sie zu Infrastruktur hinzufügen zurück, wenn Sie eine weitere Plattform-API- oder Pulse Agent-Quelle wollen.',
  'setup.completion.hero.connected.description.both':
    'Ihr Admin-Konto ist bereit und Pulse empfängt bereits Telemetrie. Öffnen Sie Infrastruktur, um das erste System zu prüfen, und kehren Sie zu Infrastruktur hinzufügen zurück, wenn Sie eine weitere Plattform-API- oder Agent-Quelle wollen.',
  'setup.completion.hero.connected.title': 'Erstes überwachtes System verbunden',
  'setup.completion.hero.empty.description':
    'Ihr Admin-Konto ist bereit. Legen Sie als Nächstes fest, was Pulse überwachen soll: einen Proxmox-Server, ein NAS, VMware oder einen beliebigen Linux-, Windows- oder macOS-Rechner.',
  'setup.completion.hero.empty.title': 'Erstes System verbinden',
  'setup.completion.nextStep.ariaLabel': 'Nächster Einrichtungsschritt',
  'setup.completion.nextStep.badge': 'Empfohlener nächster Schritt',
  'setup.completion.nextStep.detail.agent':
    'Über Infrastruktur hinzufügen können Sie jederzeit weitere Rechner hinzufügen oder eine Plattform wie Proxmox über ihre API verbinden.',
  'setup.completion.nextStep.detail.api':
    'Über Infrastruktur hinzufügen können Sie jederzeit weitere Systeme verbinden oder Pulse Agent auf Proxmox-Knoten für lokale Telemetrie wie Temperaturen und SMART-Daten installieren, sofern verfügbar.',
  'setup.completion.nextStep.detail.both':
    'Über Infrastruktur hinzufügen können Sie jederzeit weitere Systeme per API, mit dem Agent oder mit beidem verbinden.',
  'setup.completion.nextStep.detail.empty':
    'Verbinden Sie Proxmox, TrueNAS oder VMware über ihre API oder führen Sie den Pulse Agent-Installer auf einem eigenständigen Rechner aus. Auf Proxmox-Knoten kann der Agent verfügbare lokale Temperaturen und SMART-Daten ergänzen.',
  'setup.completion.nextStep.label': 'Nächster Schritt',
  'setup.completion.nextStep.summary.connected.singular':
    'Öffnen Sie Infrastruktur, um Ihr erstes verbundenes System zu prüfen.',
  'setup.completion.nextStep.summary.connected.plural':
    'Öffnen Sie Infrastruktur, um Ihre verbundenen Systeme zu prüfen.',
  'setup.completion.nextStep.summary.empty':
    'Öffnen Sie Infrastruktur hinzufügen und wählen Sie eine Plattform-API oder einen Rechner, auf dem Sie Pulse Agent installieren.',
  'setup.completion.nextStep.title.connected': 'Infrastruktur öffnen',
  'setup.completion.nextStep.title.empty': 'Erstes System zur Überwachung hinzufügen',
  'setup.completion.proActivation.action': 'Aktivierungsschlüssel eingeben',
  'setup.completion.proActivation.description':
    'Dieser Server läuft mit dem Pulse Pro Build, aber ohne aktive Lizenz. Geben Sie den Aktivierungsschlüssel aus Ihrer Kauf-E-Mail ein, um die Pro-Funktionen freizuschalten.',
  'setup.completion.proActivation.title': 'Pulse Pro aktivieren',
  'setup.completion.resource.unknownName': 'Unbekannt',
  'setup.completion.simple.title': 'Ihr Konto ist bereit',
  'setup.completion.simple.description':
    'Speichern Sie diese Zugangsdaten und wählen Sie dann, was Pulse überwachen soll.',
  'setup.completion.simple.credentials': 'Pulse zeigt Passwort und Token nur einmal an.',
  'setup.completion.simple.action': 'Auswählen, was überwacht wird',
  'setup.completion.sourceOptions.agent.description':
    'Führen Sie den Installer auf einem Linux-, Windows- oder macOS-Rechner aus. Der Agent meldet Rechnertelemetrie. Temperaturen, SMART, Docker und Kubernetes sind nur verfügbar, wenn Rechner und Einrichtung sie unterstützen.',
  'setup.completion.sourceOptions.agent.title': 'Pulse Agent',
  'setup.completion.sourceOptions.both.description':
    'Verbinden Sie Proxmox per API für den ganzen Cluster und fügen Sie den Agent auf Knoten hinzu, auf denen Sie lokale Telemetrie wie Temperaturen und SMART-Daten sehen möchten, sofern verfügbar.',
  'setup.completion.sourceOptions.both.title': 'Beides verwenden',
  'setup.completion.sourceOptions.platformApi.description':
    'Proxmox VE, Proxmox Backup Server, Proxmox Mail Gateway, TrueNAS oder VMware. Pulse liest VMs, Speicher und Zustand über die Plattform-API.',
  'setup.completion.sourceOptions.platformApi.title': 'Per API verbinden',
  'setup.completion.sourceOptions.title': 'Verbindungswege',
  'setup.progress.ariaLabel': 'Einrichtungsfortschritt',
  'setup.progress.state.completed': ', abgeschlossen',
  'setup.progress.state.current': ', aktuell',
  'setup.progress.stepAriaLabel': 'Schritt {index}: {step}{state}',
  'setup.security.action.back': 'Zurück',
  'setup.security.action.createAccount': 'Konto erstellen und fortfahren',
  'setup.security.action.settingUp': 'Einrichtung läuft...',
  'setup.security.customPassword': 'Eigenes Passwort',
  'setup.security.description':
    'Der nächste Schritt ist die Auswahl der ersten Infrastrukturquelle.',
  'setup.security.error.passwordMismatch': 'Passwörter stimmen nicht überein',
  'setup.security.error.passwordRequired': 'Bitte geben Sie ein Passwort ein',
  'setup.security.error.passwordTooShort': 'Das Passwort muss mindestens 12 Zeichen haben',
  'setup.security.error.setupFailed': 'Einrichtung fehlgeschlagen: {error}',
  'setup.security.error.telemetryLockedOn':
    'Ihr Admin-Konto wurde erstellt. Die Nutzungsstatistiken bleiben eingeschaltet, weil dieser Server PULSE_TELEMETRY=true setzt. Setzen Sie PULSE_TELEMETRY=false und starten Sie Pulse neu, um sie auszuschalten.',
  'setup.security.error.telemetryDisableFailed':
    'Ihr Admin-Konto wurde erstellt, aber die Nutzungsstatistiken konnten nicht ausgeschaltet werden. Sie können sie unter Einstellungen → System → Allgemein ausschalten.',
  'setup.security.error.usernameRequired': 'Bitte geben Sie einen Benutzernamen ein',
  'setup.security.generatedPasswordHelp':
    'Ein sicheres 20-Zeichen-Passwort wird erzeugt und auf dem nächsten Bildschirm angezeigt.',
  'setup.security.label.confirmPassword': 'Passwort bestätigen',
  'setup.security.label.password': 'Passwort',
  'setup.security.label.username': 'Benutzername',
  'setup.security.minimumPasswordHelp': 'Mindestens 12 Zeichen.',
  'setup.security.nextScreen.itemApiToken': 'Ein Admin-API-Token für Automatisierung',
  'setup.security.nextScreen.itemCredentials': 'Ihr Benutzername und Passwort',
  'setup.security.nextScreen.saveOnce':
    'Speichern Sie sie vor dem Fortfahren. Sie werden nur einmal angezeigt.',
  'setup.security.nextScreen.title': 'Auf dem nächsten Bildschirm',
  'setup.security.passwordMode.autoGenerate': 'Automatisch erzeugen',
  'setup.security.placeholder.password': 'Passwort (mind. 12 Zeichen)',
  'setup.security.placeholder.username': 'admin',
  'setup.security.showPassword.hide': 'Ausblenden',
  'setup.security.showPassword.show': 'Anzeigen',
  'setup.security.telemetry.description':
    'Beim Start und einmal täglich eine kleine Nutzungszusammenfassung senden, damit die Funktionen und Plattformen, auf die Sie sich verlassen, Priorität bekommen. Bei einem Start- oder Laufzeitfehler kann außerdem sofort eine einzelne Fehlerzusammenfassung gesendet werden. Sie enthält Zähler und An/Aus-Flags mit einer rotierenden pseudonymen Installations-ID, niemals Hostnamen, Zugangsdaten oder IP-Adressen. Sie wird niemals verkauft oder weitergegeben und ist nicht mit einem Pulse-Konto verknüpft. Jederzeit in den Einstellungen änderbar.',
  'setup.security.telemetry.title': 'Nutzungsstatistiken',
  'setup.security.title': 'Admin-Konto erstellen',
  'setup.step.firstSource': 'Erste Quelle',
  'setup.step.security': 'Sicherheit',
  'setup.step.unlockServer': 'Server entsperren',
  'setup.welcome.telemetryNotice.description':
    'Pulse sendet beim Start und einmal täglich eine kleine Nutzungszusammenfassung, die zeigt, welche Releases im Einsatz sind und welche Funktionen und Plattformen genutzt werden, damit die Entwicklung dort ansetzt, wo Pulse tatsächlich genutzt wird. Bei einem Start- oder Laufzeitfehler kann außerdem sofort eine einzelne Fehlerzusammenfassung gesendet werden. Sie enthält Zähler und An/Aus-Flags mit einer rotierenden pseudonymen Installations-ID, niemals Hostnamen, Zugangsdaten, IP-Adressen oder etwas, das Sie eingeben. Sie wird niemals verkauft, weitergegeben oder für Werbung verwendet und ist nicht mit einem Pulse-Konto oder einer Lizenz verknüpft. Sie ist standardmäßig aktiviert. Sie entscheiden im nächsten Schritt und können es jederzeit in den Einstellungen ändern.',
  'setup.welcome.telemetryNotice.title': 'Nutzungsstatistiken',
  'setup.wizard.ariaLabel': 'Pulse-Einrichtungsassistent',
  'setup.welcome.action.continueSecurity': 'Weiter zu Sicherheit',
  'setup.welcome.action.verifyToken': 'Bootstrap-Token prüfen',
  'setup.welcome.action.verifyingToken': 'Bootstrap-Token wird geprüft...',
  'setup.welcome.copyCommandTitle': 'Befehl kopieren',
  'setup.welcome.deploymentHint.choose':
    'Führen Sie den Befehl aus, der zur Pulse-Installation passt. Der Server legt vor dem Entsperren der Einrichtung keine Bereitstellungsdetails offen.',
  'setup.welcome.deploymentHint.containerized':
    'Pulse scheint in einer containerisierten Umgebung zu laufen. Führen Sie den Befehl auf dem Host aus, der den Container verwaltet, damit Sie das einmalige Setup-Token ausgeben können.',
  'setup.welcome.deploymentHint.direct':
    'Führen Sie den Befehl direkt in einer Shell auf dem Pulse-Server aus, um das einmalige Setup-Token auszugeben.',
  'setup.welcome.deploymentHint.dockerNamed':
    'Pulse scheint in Docker als Container "{containerName}" zu laufen. Führen Sie den Befehl auf dem Docker-Host aus, um das einmalige Setup-Token aus diesem Container auszugeben.',
  'setup.welcome.deploymentHint.dockerUnnamed':
    'Pulse scheint in Docker zu laufen. Führen Sie den Befehl auf dem Docker-Host aus und ersetzen Sie <pulse-container> durch den Namen des laufenden Pulse-Containers.',
  'setup.welcome.deploymentHint.lxc':
    'Pulse scheint in LXC-Container {ctid} zu laufen. Führen Sie den Befehl auf dem Proxmox-Host aus, um in diesen Container zu wechseln und das einmalige Setup-Token auszugeben.',
  'setup.welcome.deploymentLabel.containerConsole':
    'Container-Konsole (Unraid, Portainer, TrueNAS-Apps)',
  'setup.welcome.deploymentLabel.containerized': 'Containerisierte Bereitstellung',
  'setup.welcome.deploymentLabel.direct': 'Direkte Host-Installation',
  'setup.welcome.deploymentLabel.docker':
    'Docker (anderen Containernamen einsetzen, falls er nicht pulse lautet)',
  'setup.welcome.deploymentLabel.lxc': 'LXC-Container',
  'setup.welcome.error.copyCommandFailed': 'Befehl konnte nicht kopiert werden',
  'setup.welcome.error.invalidBootstrapToken':
    'Ungültiges Bootstrap-Token. Bitte prüfen und erneut versuchen.',
  'setup.welcome.error.missingBootstrapToken': 'Bitte geben Sie das Bootstrap-Token ein',
  'setup.welcome.error.snapshotPaste':
    'Das sieht nach dem verschlüsselten Inhalt der Datei .bootstrap_token aus, nicht nach dem rohen Setup-Token. Führen Sie den passenden Befehl aus und fügen Sie die ausgegebene Token-Zeichenfolge ein.',
  'setup.welcome.error.tooManyAttempts':
    'Zu viele Versuche. Warten Sie 5 Minuten und versuchen Sie es erneut.',
  'setup.welcome.error.validationUnavailable':
    'Pulse konnte das Token nicht prüfen. Stellen Sie sicher, dass Pulse läuft, laden Sie die Seite neu und versuchen Sie es erneut.',
  'setup.welcome.hero.coverage':
    'Verbinden Sie eine Plattform-API, installieren Sie Pulse Agent oder verwenden Sie beides für vollständige Abdeckung.',
  'setup.welcome.hero.step.admin': 'Admin-Konto erstellen',
  'setup.welcome.hero.step.source': 'Erste Quelle wählen',
  'setup.welcome.hero.step.unlock': 'Diesen Pulse-Server entsperren',
  'setup.welcome.hero.stepsIntro': 'Drei Schritte:',
  'setup.welcome.hero.stepsThen': 'dann',
  'setup.welcome.hero.title': 'Willkommen bei Pulse',
  'setup.welcome.placeholder.bootstrapToken': 'Bootstrap-Token einfügen',
  'setup.welcome.simple.intro': 'Zeigen Sie zuerst, dass dieser Server Ihnen gehört.',
  'setup.welcome.simple.choose': 'Wie ist Pulse installiert?',
  'setup.welcome.simple.direct': 'Auf dem Server',
  'setup.welcome.simple.console': 'Container-App',
  'setup.welcome.simple.run':
    'Führen Sie diesen Befehl aus. Er zeigt nach „Token:“ einen Einrichtungscode. Fügen Sie ihn unten ein.',
  'setup.welcome.simple.code': 'Einrichtungscode',
  'setup.welcome.simple.verify': 'Weiter',
  'setup.welcome.simple.verifying': 'Wird geprüft...',
  'setup.welcome.simple.missing': 'Fügen Sie zuerst den Einrichtungscode ein.',
  'setup.welcome.simple.invalid':
    'Dieser Code hat nicht funktioniert. Führen Sie den Befehl erneut aus und kopieren Sie alles nach „Token:“.',
  'setup.welcome.simple.snapshot':
    'Das ist der Inhalt einer Datei, nicht der Einrichtungscode. Führen Sie den Befehl oben aus und kopieren Sie den Text nach „Token:“.',
  'setup.welcome.simple.unavailable':
    'Pulse konnte den Code nicht prüfen. Stellen Sie sicher, dass Pulse läuft, laden Sie die Seite neu und versuchen Sie es erneut.',
  'setup.welcome.simple.usage':
    'Pulse sendet einmal täglich eine kleine Nutzungsübersicht. Sie können das in den Einstellungen abschalten.',
  'setup.welcome.success.commandCopied': 'Befehl in Zwischenablage kopiert',
  'setup.welcome.telemetryNotice.detailsLink': 'Details',
  'setup.welcome.tokenHelp.afterVerify':
    'Nachdem Pulse dieses Token geprüft hat, erstellen Sie im nächsten Schritt das Admin-Konto für diesen Server.',
  'setup.welcome.tokenHelp.docker':
    'Dieses einmalige Bootstrap-Token entsperrt nur die Ersteinrichtung. Führen Sie den obigen Befehl aus und fügen Sie die ausgegebene Token-Zeichenfolge ein. Nach der Prüfung erstellen Sie das Admin-Konto, und Pulse erzeugt das langlebige API-Token separat.',
  'setup.welcome.tokenHelp.host':
    'Dieses einmalige Bootstrap-Token entsperrt nur die Ersteinrichtung auf diesem Pulse-Server. Führen Sie den obigen Befehl aus und fügen Sie die ausgegebene Token-Zeichenfolge ein. Es ist nicht Ihr Admin-Passwort und nicht das API-Token, das Sie nach der Einrichtung verwenden.',
  'setup.welcome.tokenHelp.generic':
    'Dieses einmalige Bootstrap-Token entsperrt nur die Ersteinrichtung auf diesem Pulse-Server. Führen Sie den passenden Befehl aus und fügen Sie die ausgegebene Zeichenfolge ein. Es ist weder Ihr Admin-Passwort noch ein langlebiges API-Token.',
  'setup.welcome.tokenHelp.title': 'Was dieses Token macht',
  'setup.welcome.unlockTitle': 'Einrichtung entsperren',
  'settings.general.appearance.title': 'Darstellung',
  'settings.general.fullWidth.description':
    'Nutzen Sie auf großen Monitoren die gesamte verfügbare Bildschirmbreite.',
  'settings.general.fullWidth.title': 'Volle Breite',
  'settings.general.docker.envHint': 'Kann auch über Umgebungsvariable gesetzt werden:',
  'settings.general.docker.section.description':
    'Steuern Sie, wie {sourceLabel}-Updateaktionen in Pulse angezeigt werden.',
  'settings.general.docker.section.title': '{sourceLabel}-Updates',
  'settings.general.docker.toggle.description':
    'Blendet {sourceLabel}-Aktionen "Update" aus. Verfügbare Updates bleiben sichtbar.',
  'settings.general.docker.toggle.title': 'Update-Schaltflächen ausblenden',
  'settings.general.guestDocker.section.title': 'Docker in Proxmox-LXCs',
  'settings.general.guestDocker.section.description':
    'Docker-Container in Proxmox-LXC-Gästen erkennen, ohne in jedem Gast einen Agent zu installieren.',
  'settings.general.guestDocker.toggle.title': 'Docker in LXC-Gästen erkennen',
  'settings.general.guestDocker.toggle.summary':
    'Listet nur Container und deren Auslastung auf. Pulse prüft jeden Gast mit pct exec über den Node-Agent.',
  'settings.general.guestDocker.toggle.description':
    'Wenn aktiviert, führt Pulse begrenzte pct-exec-Prüfungen über verbundene Proxmox-Node-Agents aus, um Docker in LXC-Gästen zu finden und deren Container aufzulisten. Gäste mit eigenem Agent werden übersprungen. Pulse erfasst nur Containerliste und Auslastung — keine Inspect-, Umgebungs-, Mount-, Befehls- oder Prozessdetails.',
  'settings.general.guestDocker.requirements':
    'Erfordert einen Pulse-Agent auf dem Proxmox-Node mit aktivierter Befehlsausführung. Nur für Administratoren.',
  'settings.general.language.ariaLabel': 'App-Sprache',
  'settings.general.language.description':
    'Verwenden Sie diese Sprache für die App-Oberfläche. Befehle, Ressourcennamen und API-Felder bleiben unverändert.',
  'settings.general.language.title': 'Sprache',
  'settings.general.monitoringCadence.current': 'Aktueller Takt: {seconds} Sekunden ({duration})',
  'settings.general.monitoringCadence.custom.description':
    'Sekunden eingeben ({min}-{max}). Gilt für alle Cluster.',
  'settings.general.monitoringCadence.custom.title': 'Benutzerdefiniertes Abfrageintervall',
  'settings.general.monitoringCadence.description':
    'Kürzere Intervalle verbrauchen mehr API und CPU auf jedem Knoten.',
  'settings.general.monitoringCadence.duration.minute': '{count} Minute',
  'settings.general.monitoringCadence.duration.minutes': '{count} Minuten',
  'settings.general.monitoringCadence.duration.underMinute': 'unter einer Minute',
  'settings.general.monitoringCadence.envLocked': 'Wird über Umgebungsvariable {envVar} verwaltet.',
  'settings.general.monitoringCadence.preset.balanced': 'Ausgewogen ({duration})',
  'settings.general.monitoringCadence.preset.custom': 'Benutzerdefiniert',
  'settings.general.monitoringCadence.preset.low': 'Niedrig ({duration})',
  'settings.general.monitoringCadence.preset.realtime': 'Echtzeit ({duration})',
  'settings.general.monitoringCadence.preset.veryLow': 'Sehr niedrig ({duration})',
  'settings.general.monitoringCadence.section.description':
    'Steuern Sie, wie oft Pulse Proxmox VE-Knoten abfragt.',
  'settings.general.monitoringCadence.section.title': 'Monitoring-Takt',
  'settings.general.telemetry.summary':
    'Pulse sendet beim Start, einmal täglich und nach einem Fehler eine Nutzungszusammenfassung: eine rotierende Installations-ID, Version, Plattform, Anzahlen und Funktionsnutzung, bis zu 90 Tage gespeichert. Sie enthält niemals Namen, Adressen oder Zugangsdaten. Mit diesem Schalter schalten Sie sie aus.',
  'settings.general.telemetry.description':
    'Helfen Sie, Pulse zu verbessern, indem Sie beim Start und einmal täglich eine Nutzungszusammenfassung teilen. Bei einem Start- oder Laufzeitfehler kann außerdem sofort eine einzelne Fehlerzusammenfassung gesendet werden, solange Telemetrie aktiviert ist. Payload anzeigen zeigt die Felder, die Pulse senden würde (mit einer beispielhaften Installations-ID, wenn keine gültige, nicht abgelaufene Installations-ID verfügbar ist): eine rotierende pseudonyme Installations-ID, normalisierte Release-Identität, Laufzeitplattform, grobe Kategorien für Bereitstellungsart und Lebenszyklus, aggregierte Ressourcen- und Ergebniszahlen, grobe Funktionsflags, inhaltsfreie Nutzungszähler für Patrol, Assistant und Capability-APIs sowie vier sitzungsdeduplizierte Zähler zur Nutzung des Workload-Verlaufs. Er enthält niemals Hostnamen, Zugangsdaten, Infrastrukturkennungen, URLs, Pfade, Gebietsschema, Browser-Ereignisse, Clickstream-Daten, Prompts, Chatnachrichten, Befehlstexte, Aktionsausgaben, Token-Werte, Namen, E-Mail-Adressen oder IP-Adressen. Er wird niemals verkauft, an andere weitergegeben oder für Werbung verwendet und ist nicht mit einem Pulse-Konto oder einer Lizenz verknüpft. Telemetriezeilen werden bis zu 90 Tage aufbewahrt, und Anfrage-IP-Adressen werden nur kurzzeitig für Rate-Limiting verwendet und nicht in Telemetriezeilen gespeichert.',
  'settings.general.temperature.description': 'Temperaturen in Celsius oder Fahrenheit anzeigen.',
  'settings.general.temperature.title': 'Temperatureinheit',
  'settings.general.telemetry.copyJson': 'JSON kopieren',
  'settings.general.telemetry.disabledPreview':
    'Telemetrie ist derzeit deaktiviert. Diese Vorschau zeigt die aktuellen Felder und Zähler, die Pulse bei Aktivierung senden würde, mit einer beispielhaften Installations-ID, wenn keine gültige, nicht abgelaufene Installations-ID verfügbar ist.',
  'settings.general.telemetry.fullDetails': 'Details',
  'settings.general.telemetry.payloadAriaLabel': 'Telemetrie-Payload-Vorschau',
  'settings.general.telemetry.payloadTitle': 'Aktueller Heartbeat-Payload',
  'settings.general.telemetry.previewPayload': 'Payload anzeigen',
  'settings.general.telemetry.refreshPayload': 'Payload aktualisieren',
  'settings.general.telemetry.resetId': 'ID zurücksetzen',
  'settings.general.telemetry.section.description':
    'Steuern Sie ausgehende Nutzungstelemetrie von dieser Pulse-Instanz.',
  'settings.general.telemetry.section.title': 'Nutzungsdaten und Datenschutz',
  'settings.general.telemetry.title': 'Ausgehende Nutzungstelemetrie',
  'settings.general.theme.description': 'Wählen Sie hell, dunkel oder die Systemeinstellung.',
  'settings.general.theme.option.dark': 'Dunkel',
  'settings.general.theme.option.light': 'Hell',
  'settings.general.theme.option.system': 'System',
  'settings.general.theme.title': 'Designpräferenz',
  'settings.header.api.description':
    'Erstellen und verwalten Sie begrenzte Pulse-Tokens für Agents, Automatisierung und externe Integrationen.',
  'settings.header.api.title': 'API-Zugriff',
  'settings.header.infrastructure.description':
    'Fügen Sie Infrastruktur hinzu, finden Sie sie automatisch, und prüfen Sie, was Pulse überwacht.',
  'settings.header.infrastructure.readOnlyDescription':
    'Prüfen Sie die aktuell überwachten Hauptsysteme und den Reporting-Status. Einrichtungsänderungen bleiben in dieser schreibgeschützten Sitzung nicht verfügbar.',
  'settings.header.infrastructure.title': 'Infrastruktur',
  'settings.header.monitoringAvailability.description':
    'Überwachen Sie Endgeräte und Dienste nur über Ping-, TCP- und HTTP-Prüfungen.',
  'settings.header.monitoringAvailability.title': 'Verfügbarkeitsprüfungen',
  'settings.header.organizationAccess.description':
    'Verwalten Sie Einladungen, Mitgliederrollen und Eigentumsübertragungen der Organisation.',
  'settings.header.organizationAccess.title': 'Organisationszugriff',
  'settings.header.organizationBilling.description':
    'Prüfen Sie Organisationsplan, geltende Nutzungsrichtlinien und Abonnementstatus für bezahlten Zugriff.',
  'settings.header.organizationBilling.title': 'Abrechnung & Nutzung',
  'settings.header.organizationBillingAdmin.description':
    'Prüfen und verwalten Sie den Abrechnungsstatus aller Mandanten (nur Hosted-Modus).',
  'settings.header.organizationBillingAdmin.title': 'Abrechnungsadmin',
  'settings.header.organizationOverview.description':
    'Prüfen Sie Organisationsdaten, Mitgliederumfang und Eigentum.',
  'settings.header.organizationOverview.title': 'Organisationsübersicht',
  'settings.header.organizationSharing.description':
    'Teilen Sie Ressourcen zwischen Organisationen mit begrenztem Zugriff.',
  'settings.header.organizationSharing.title': 'Organisationsfreigabe',
  'settings.header.securityAudit.description':
    'Sehen Sie Sicherheitsereignisse, Anmeldeversuche und Konfigurationsänderungen.',
  'settings.header.securityAudit.title': 'Audit-Protokoll',
  'settings.header.securityAuth.description':
    'Verwalten Sie passwortbasierte Authentifizierung und Zugangsdatenrotation.',
  'settings.header.securityAuth.title': 'Authentifizierung',
  'settings.header.securityDataHandling.description':
    'Sehen Sie, welche überwachten Ressourcendetails zusammengefasst werden dürfen, lokal bleiben müssen oder redigiert sind.',
  'settings.header.securityDataHandling.title': 'Ressourcenschutz',
  'settings.header.securityOverview.description':
    'Sehen Sie Ihre Sicherheitslage auf einen Blick und überwachen Sie den Authentifizierungsstatus.',
  'settings.header.securityOverview.title': 'Sicherheitsübersicht',
  'settings.header.securityRoles.description':
    'Definieren Sie eigene Rollen und verwalten Sie granulare Berechtigungen für Benutzer und Tokens.',
  'settings.header.securityRoles.title': 'Rollen',
  'settings.header.securitySso.description': 'Konfigurieren Sie OIDC- und SAML-Identity-Provider.',
  'settings.header.securitySso.title': 'Single-Sign-On-Anbieter',
  'settings.header.securityUsers.description':
    'Weisen Sie Benutzern Rollen zu und sehen Sie effektive Berechtigungen in Ihrer Infrastruktur.',
  'settings.header.securityUsers.title': 'Benutzerzugriff',
  'settings.header.securityWebhooks.description':
    'Konfigurieren Sie die Echtzeit-Zustellung von Audit-Ereignissen an externe Systeme.',
  'settings.header.securityWebhooks.title': 'Audit-Webhooks',
  'settings.header.systemAi.description':
    'Konfigurieren Sie Anbieter, Standardmodelle, Anbieterzustand, Budget und Nutzung für Pulse Intelligence.',
  'settings.header.systemAi.title': 'Anbieter & Modelle',
  'settings.header.systemAiAgents.description':
    'Verbinden Sie Claude Code, Codex und andere MCP-Clients mit den kontrollierten Tools von Pulse.',
  'settings.header.systemAiAgents.title': 'Externe Agenten',
  'settings.header.systemAiPatrol.description':
    'Legen Sie fest, wann Patrol läuft, was Patrol startet und welches Modell verwendet wird.',
  'settings.header.systemAiPatrol.title': 'Patrol',
  'settings.header.systemBilling.description': 'Plan, Lizenz und Patrol-Modus für diese Instanz.',
  'settings.header.systemBilling.title': 'Pläne & Abrechnung',
  'settings.header.systemGeneral.description':
    'Verwalten Sie Darstellung, Layout und Standard-Monitoring-Takt.',
  'settings.header.systemGeneral.title': 'Allgemein',
  'settings.header.systemNetwork.description':
    'Konfigurieren Sie öffentliche URL, CORS, Einbettung und Netzwerkgrenzen für Webhooks.',
  'settings.header.systemNetwork.title': 'Netzwerk',
  'settings.header.systemRecovery.description':
    'Verwalten Sie Backup-/Snapshot-Abfragen sowie Export- und Importabläufe der Konfiguration.',
  'settings.header.systemRecovery.title': 'Wiederherstellung',
  'settings.header.systemCloudCompanion.description':
    'Konfigurieren Sie externe Ausfall-Watchdog-Alarme und direkten Browser-Fernzugriff ohne Portweiterleitung.',
  'settings.header.systemCloudCompanion.title': 'Cloud Companion',
  'settings.header.systemRelay.description':
    'Verbinden Sie gekoppelte Pulse-Mobile-Geräte mit dieser Instanz. Pulse Mobile wird am 31. März 2027 eingestellt. Gekoppelte Telefone funktionieren bis dahin weiter.',
  'settings.header.systemRelay.title': 'Pulse Mobile',
  'settings.header.systemUpdates.description':
    'Suchen Sie nach neuen Pulse-Versionen, wählen Sie einen Update-Kanal und verwalten Sie automatische Updates. Agent-Updates bleiben unter Infrastruktur.',
  'settings.header.systemUpdates.title': 'Updates',
  'settings.header.supportDiagnostics.description':
    'Führen Sie Zustandsprüfungen aus, validieren Sie Verbindungen und exportieren Sie Troubleshooting-Snapshots.',
  'settings.header.supportDiagnostics.title': 'Diagnose & Zustand',
  'settings.header.supportLogs.description':
    'Sehen Sie, was Pulse gerade protokolliert, und laden Sie ein Support-Paket herunter.',
  'settings.header.supportLogs.title': 'Systemprotokolle',
  'settings.header.supportReporting.description':
    'Exportieren Sie Inventardaten und erstellen Sie Leistungsberichte.',
  'settings.header.supportReporting.title': 'Daten & Berichte',
  'settings.nav.group.infrastructure': 'Infrastruktur',
  'settings.nav.group.monitoring': 'Monitoring',
  'settings.nav.group.organization': 'Organisation',
  'settings.nav.group.pulseIntelligence': 'Pulse Intelligence',
  'settings.nav.group.security': 'Sicherheit',
  'settings.nav.group.support': 'Support',
  'settings.nav.group.system': 'System',
  'settings.nav.item.apiAccess': 'API-Zugriff',
  'settings.nav.item.auditLog': 'Audit-Protokoll',
  'settings.nav.item.auditWebhooks': 'Audit-Webhooks',
  'settings.nav.item.authentication': 'Authentifizierung',
  'settings.nav.item.availabilityChecks': 'Verfügbarkeitsprüfungen',
  'settings.nav.item.billing': 'Abrechnung',
  'settings.nav.item.billingAdmin': 'Abrechnungsadmin',
  'settings.nav.item.dataReports': 'Daten & Berichte',
  'settings.nav.item.diagnosticsHealth': 'Diagnose & Zustand',
  'settings.nav.item.externalAgents': 'Externe Agenten',
  'settings.nav.item.general': 'Allgemein',
  'settings.nav.item.infrastructure': 'Infrastruktur',
  'settings.nav.item.network': 'Netzwerk',
  'settings.nav.item.organizationAccess': 'Zugriff',
  'settings.nav.item.organizationOverview': 'Übersicht',
  'settings.nav.item.patrol': 'Patrol',
  'settings.nav.item.plans': 'Pläne & Abrechnung',
  'settings.nav.item.providerModels': 'Anbieter & Modelle',
  'settings.nav.item.recovery': 'Wiederherstellung',
  'settings.nav.item.cloudCompanion': 'Cloud Companion',
  'settings.nav.item.remoteAccess': 'Pulse Mobile',
  'settings.nav.item.resourcePrivacy': 'Ressourcenschutz',
  'settings.nav.item.roles': 'Rollen',
  'settings.nav.item.securityOverview': 'Sicherheitsübersicht',
  'settings.nav.item.sharing': 'Freigabe',
  'settings.nav.item.singleSignOn': 'Single Sign-On',
  'settings.nav.item.systemLogs': 'Systemprotokolle',
  'settings.nav.item.updates': 'Updates',
  'settings.nav.item.users': 'Benutzer',
  'settings.shell.collapseSidebarLabel': 'Einstellungsnavigation einklappen',
  'settings.shell.configurationLoading': 'Konfiguration wird geladen...',
  'settings.shell.discardLabel': 'Verwerfen',
  'settings.shell.leaveConfirmation':
    'Nicht gespeicherte Änderungen gehen verloren. Änderungen verwerfen und Seite verlassen?',
  'settings.shell.expandSidebarLabel': 'Einstellungsnavigation ausklappen',
  'settings.shell.loading': 'Einstellungen werden geladen...',
  'settings.shell.mobileBackLabel': 'Einstellungen',
  'settings.shell.mobileCloseLabel': 'Einstellungsnavigation schließen',
  'settings.shell.navigationAriaLabel': 'Einstellungsnavigation',
  'settings.shell.navigationTitle': 'Einstellungen',
  'settings.shell.saveChangesLabel': 'Änderungen speichern',
  'settings.shell.searchEmpty': 'Keine Einstellungen für "{query}" gefunden',
  'settings.shell.searchPlaceholder': 'Einstellungen suchen...',
  'settings.shell.showAll': 'Alle Einstellungen anzeigen',
  'settings.shell.showFewer': 'Weniger Einstellungen anzeigen',
  'settings.shell.unsavedDescription':
    'Ihre Änderungen gehen verloren, wenn Sie diese Seite verlassen.',
  'settings.shell.unsavedTitle': 'Nicht gespeicherte Änderungen',
} as const satisfies Partial<I18nCatalog>;
