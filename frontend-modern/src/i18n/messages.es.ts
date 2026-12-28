import type { I18nCatalog } from './messages';

export const ES_MESSAGE_OVERRIDES = {
  'pricing.handoff.description.afterLink': '.',
  'pricing.handoff.description.beforeLink': 'Si la redirección no comienza automáticamente,',
  'pricing.handoff.link.publicPricing': 'continúa al sitio público de precios',
  'pricing.handoff.link.pulseAccount': 'continúa a Pulse Account',
  'pricing.handoff.title.publicPricing': 'Redirigiendo a precios',
  'pricing.handoff.title.pulseAccount': 'Redirigiendo a Pulse Account',
  'alerts.activation.switchLabel': 'Enviar notificaciones',
  'alerts.activation.toast.activated':
    'Notificaciones activadas. Ahora recibirás avisos cuando se detecten problemas.',
  'alerts.activation.toast.activateFailed':
    'No se pudieron activar las notificaciones. Inténtalo de nuevo.',
  'alerts.activation.toast.deactivated':
    'Notificaciones pausadas. Pulse seguirá detectando y mostrando alertas activas.',
  'alerts.activation.toast.deactivateFailed':
    'No se pudieron pausar las notificaciones. Inténtalo de nuevo.',
  'alerts.investigate.failed': 'No se pudo iniciar la verificación de Patrol',
  'alerts.investigate.iconLabel': 'Pedir a Patrol que investigue {alertType} en {resourceName}',
  'alerts.investigate.iconLabelAt':
    'Pedir a Patrol que investigue {alertType} en {resourceName}, {startedAt}',
  'alerts.investigate.label': 'Pedir a Patrol que investigue',
  'alerts.investigate.title': 'Pedir a Patrol que investigue esta alerta',
  'alerts.investigate.triggered':
    'Patrol está investigando {resourceName}. Los hallazgos aparecen en la página de Patrol.',
  'alerts.nav.ariaLabel': 'Navegación de alertas',
  'alerts.nav.collapseSidebar': 'Contraer barra lateral',
  'alerts.nav.expandSidebar': 'Expandir barra lateral',
  'alerts.nav.title': 'Alertas',
  'alerts.overview.action.acknowledge': 'Reconocer',
  'alerts.overview.action.acknowledgeAll': 'Reconocer todas ({count})',
  'alerts.overview.action.acknowledging': 'Reconociendo...',
  'alerts.overview.action.cancel': 'Cancelar',
  'alerts.overview.action.hideAcknowledged': 'Ocultar reconocidas',
  'alerts.overview.action.hideTimeline': 'Ocultar línea de tiempo',
  'alerts.overview.action.moreActions': 'Más',
  'alerts.overview.action.lessActions': 'Menos',
  'alerts.overview.action.processing': 'Procesando...',
  'alerts.overview.action.resume': 'Reanudar',
  'alerts.overview.action.showAcknowledged': 'Mostrar reconocidas',
  'alerts.overview.action.timeline': 'Línea de tiempo',
  'alerts.overview.action.snooze': 'Posponer',
  'alerts.overview.action.unacknowledge': 'Quitar reconocimiento',
  'alerts.overview.group.acknowledge': 'Reconocer todas ({count})',
  'alerts.overview.group.hide': 'Ocultar',
  'alerts.overview.group.linkedSignal': '+{count} señal vinculada',
  'alerts.overview.group.linkedSignals': '+{count} señales vinculadas',
  'alerts.overview.group.pmgGateway': 'Toda la pasarela',
  'alerts.overview.group.pmgNode': 'Específico del nodo',
  'alerts.overview.group.related': '+{count} relacionadas',
  'alerts.overview.synthesis.title.supported': 'Causa de infraestructura respaldada',
  'alerts.overview.synthesis.title.observationSet': 'Conjunto de observaciones relacionadas',
  'alerts.overview.synthesis.failure.runtime': 'Ejecución',
  'alerts.overview.synthesis.failure.networkPath': 'Ruta de red',
  'alerts.overview.synthesis.failure.applicationResponse': 'Respuesta de aplicación',
  'alerts.overview.synthesis.failure.certificate': 'Certificado',
  'alerts.overview.synthesis.failure.dependency': 'Dependencia',
  'alerts.overview.synthesis.failure.evidenceCoverage': 'Cobertura de evidencia',
  'alerts.overview.synthesis.counts':
    '{affected} recursos afectados · {observations} observaciones',
  'alerts.overview.synthesis.review': 'Revisar la evidencia de la síntesis',
  'alerts.overview.synthesis.challenge.supported':
    'Expande cada señal vinculada y compara su tiempo antes de aceptar esta causa.',
  'alerts.overview.synthesis.challenge.observationSet':
    'Estas observaciones están relacionadas, pero Pulse no ha establecido una causa raíz.',
  'alerts.overview.acknowledgedBadge': 'Reconocida',
  'alerts.overview.empty.description': 'Las alertas aparecerán aquí cuando se superen los umbrales',
  'alerts.overview.empty.title': 'No hay alertas activas',
  'alerts.overview.filteredEmpty.all': 'No hay alertas activas',
  'alerts.overview.filteredEmpty.unacknowledged': 'No hay alertas sin reconocer',
  'alerts.overview.hydration.pending.description':
    'Pulse está confirmando el estado actual de los incidentes antes de indicar que todo está bien.',
  'alerts.overview.hydration.pending.title': 'Comprobando alertas activas',
  'alerts.overview.hydration.retry': 'Reintentar',
  'alerts.overview.hydration.unavailable.description':
    'Pulse no pudo confirmar el estado actual de los incidentes. Esta página no indicará que todo está bien hasta que los datos de alertas estén disponibles.',
  'alerts.overview.hydration.unavailable.title':
    'El estado de las alertas activas no está disponible temporalmente',
  'alerts.overview.nodePrefix': 'en {node}',
  'alerts.overview.notification.acknowledged': 'Alerta reconocida',
  'alerts.overview.notification.acknowledgeFailed': 'No se pudo reconocer la alerta',
  'alerts.overview.notification.bulkFailure.singular': 'No se pudo reconocer {count} alerta.',
  'alerts.overview.notification.bulkFailure.plural': 'No se pudieron reconocer {count} alertas.',
  'alerts.overview.notification.bulkFailureGeneric': 'No se pudieron reconocer las alertas',
  'alerts.overview.notification.bulkSuccess.singular': '{count} alerta reconocida.',
  'alerts.overview.notification.bulkSuccess.plural': '{count} alertas reconocidas.',
  'alerts.overview.notification.restored': 'Alerta restaurada',
  'alerts.overview.notification.restoreFailed': 'No se pudo restaurar la alerta',
  'alerts.overview.notification.resumed': 'Notificaciones de alerta reanudadas',
  'alerts.overview.notification.resumeFailed': 'No se pudieron reanudar las notificaciones',
  'alerts.overview.notification.snoozed': 'Alerta pospuesta hasta {until}',
  'alerts.overview.notification.snoozeFailed': 'No se pudo posponer la alerta',
  'alerts.overview.paused.description':
    'Activa las alertas para reanudar la monitorización y desbloquear las pestañas de configuración',
  'alerts.overview.paused.title': 'Las alertas están pausadas',
  'alerts.overview.section.activeAlerts': 'Alertas activas',
  'alerts.overview.summary.warning': 'Avisos: {count}',
  'alerts.overview.summary.critical': 'Críticas: {count}',
  'alerts.delivery.paused.title': 'Las notificaciones están en pausa',
  'alerts.delivery.paused.action': 'Activar el envío',
  'alerts.delivery.paused.setupLink': 'Configurar adónde van las alertas',
  'alerts.delivery.paused.reason.detectionOff':
    'Las alertas están desactivadas en la configuración de alertas.',
  'alerts.delivery.paused.reason.snoozed': 'El envío de notificaciones está pospuesto.',
  'alerts.delivery.paused.reason.notActivated': 'El envío de notificaciones está desactivado.',
  'alerts.delivery.paused.consequence.destinations':
    'Pulse sigue detectando alertas, pero ninguna se enviará a los destinos de abajo. Los mensajes de prueba omiten la pausa, así que una prueba correcta no significa que las alertas reales lleguen.',
  'alerts.delivery.paused.consequence.destinationsDetectionOff':
    'Mientras las alertas estén desactivadas, Pulse no genera alertas nuevas y ninguna se enviará a los destinos de abajo. Los mensajes de prueba omiten la pausa, así que una prueba correcta no significa que las alertas reales lleguen.',
  'alerts.delivery.paused.consequence.overview':
    'Pulse sigue detectando las alertas de abajo, pero nadie recibe avisos sobre ellas.',
  'alerts.delivery.paused.consequence.overviewDetectionOff':
    'Mientras las alertas estén desactivadas, Pulse no genera alertas nuevas y nadie recibe avisos.',
  'alerts.overview.removeDockerHost.label': 'Quitar host',
  'alerts.overview.removeDockerHost.online':
    '{name} vuelve a enviar informes, así que no se ha quitado.',
  'alerts.overview.removeDockerHost.title': '¿Quitar {name} de Pulse?',
  'alerts.overview.removeDockerHost.description':
    'Úselo cuando el host ya no exista. Pulse cierra sus alertas y lo quita de Docker. Si vuelve más adelante, puede que haya que instalar de nuevo su agente. Si la máquina solo está apagada, posponga la alerta.',
  'alerts.overview.removeDockerHost.done': '{name} se ha quitado de Pulse',
  'alerts.overview.removeDockerHost.failed': 'No se pudo quitar el host.',
  'alerts.overview.snooze.description':
    'Pausa las notificaciones y el escalado de este incidente. La monitorización continúa y la resolución se sigue detectando.',
  'alerts.overview.snooze.option.eightHours': 'Durante 8 horas',
  'alerts.overview.snooze.option.oneHour': 'Durante 1 hora',
  'alerts.overview.snooze.option.sevenDays': 'Durante 7 días',
  'alerts.overview.snooze.option.tomorrowMorning': 'Hasta mañana a las 9:00',
  'alerts.overview.snooze.option.twoHours': 'Durante 2 horas',
  'alerts.overview.snooze.title': 'Posponer esta alerta',
  'alerts.overview.snoozedBadge': 'Pospuesta',
  'alerts.overview.snoozedUntil': 'Pospuesta hasta {until}',
  'alerts.overview.startedAt': 'Inicio: {startedAt}',
  'alerts.overview.stats.acknowledged': 'Reconocidas',
  'alerts.overview.stats.triggered24h': 'Activadas (24h)',
  'alerts.overview.stats.workloadOverrides': 'Excepciones de cargas',
  'alerts.page.actions.description':
    'Revisa aprobaciones, ejecuta acciones listas y consulta lo que ocurrió.',
  'alerts.page.actions.title': 'Acciones',
  'alerts.page.default.description':
    'Revisa incidentes activos, el historial de alertas, umbrales, notificaciones y programaciones.',
  'alerts.page.default.title': 'Alertas',
  'alerts.page.destinations.title': 'Notificaciones',
  'alerts.page.history.description':
    'Busca alertas anteriores, revisa líneas de tiempo de incidentes e inspecciona la frecuencia de alertas.',
  'alerts.page.history.title': 'Historial de alertas',
  'alerts.page.overview.title': 'Resumen de alertas',
  'alerts.page.schedule.description':
    'Define horas de silencio, agrupación, enfriamiento, recuperación y escalado para la entrega de alertas.',
  'alerts.page.schedule.title': 'Programación de entregas',
  'alerts.page.thresholds.description':
    'Ajusta umbrales y excepciones específicas para infraestructura, cargas e integraciones.',
  'alerts.page.thresholds.title': 'Umbrales de alerta',
  'alerts.tabs.disabledTitle': 'Activa las alertas para configurar este ajuste',
  'alerts.tabs.group.configuration': 'Configuración',
  'alerts.tabs.group.status': 'Estado',
  'alerts.tabs.destinations': 'Notificaciones',
  'alerts.tabs.actions': 'Acciones',
  'alerts.tabs.history': 'Historial',
  'alerts.tabs.overview': 'Resumen',
  'alerts.tabs.schedule': 'Programación',
  'alerts.tabs.thresholds': 'Umbrales',
  'alerts.timeline.acknowledged': 'reconocida',
  'alerts.timeline.closedAt': 'cerrado {closedAt}',
  'alerts.timeline.empty': 'Aún no hay eventos en la línea de tiempo.',
  'alerts.timeline.failure': 'No se pudo cargar la línea de tiempo.',
  'alerts.timeline.filterEmpty':
    'Ningún evento de la línea de tiempo coincide con los filtros seleccionados.',
  'alerts.timeline.filterLabel.compact': 'Filtros',
  'alerts.timeline.filterLabel.panel': 'Filtrar eventos:',
  'alerts.timeline.heading': 'Incidente',
  'alerts.timeline.loading': 'Cargando línea de tiempo...',
  'alerts.timeline.event.alertAcknowledged': 'Reconocida',
  'alerts.timeline.event.alertFired': 'Activada',
  'alerts.timeline.event.alertResolved': 'Resuelta',
  'alerts.timeline.event.alertUnacknowledged': 'Sin reconocer',
  'alerts.timeline.event.alertSnoozed': 'Pospuesta',
  'alerts.timeline.event.alertUnsnoozed': 'Reanudada',
  'alerts.timeline.event.aiAnalysis': 'Patrol',
  'alerts.timeline.event.command': 'Comando',
  'alerts.timeline.event.note': 'Nota',
  'alerts.timeline.event.runbook': 'Runbook',
  'alerts.timeline.noteLabel': 'Nota del incidente',
  'alerts.timeline.notePlaceholder': 'Añade una nota para este incidente...',
  'alerts.timeline.openedAt': 'abierto {openedAt}',
  'alerts.timeline.quickFilter.all': 'Todas',
  'alerts.timeline.quickFilter.none': 'Ninguna',
  'alerts.timeline.retry': 'Reintentar',
  'alerts.timeline.saveNote': 'Guardar nota',
  'alerts.timeline.savingNote': 'Guardando...',
  'alerts.timeline.unavailable': 'No hay línea de tiempo de incidente disponible.',
  'runtimeHome.openingWorkspace': 'Abriendo el espacio de trabajo...',
  'setup.completion.action.addInfrastructure': 'Agregar infraestructura',
  'setup.completion.action.copyAdminToken': 'Copiar token de API de administrador',
  'setup.completion.action.copyPassword': 'Copiar contraseña',
  'setup.completion.action.downloadCredentials': 'Descargar credenciales',
  'setup.completion.action.installAgent': 'Instalar Pulse Agent',
  'setup.completion.action.openInfrastructure': 'Abrir Infraestructura',
  'setup.completion.connectedSummary.singular': 'Conectado ({count} sistema)',
  'setup.completion.connectedSummary.plural': 'Conectados ({count} sistemas)',
  'setup.completion.credentials.apiTokenLabel': 'Token de API de administrador',
  'setup.completion.credentials.badge': 'Se muestra durante la configuración',
  'setup.completion.credentials.continuation.empty': 'Agregar infraestructura.',
  'setup.completion.credentials.continuation.connected':
    'Infraestructura o Agregar infraestructura.',
  'setup.completion.credentials.description':
    'Guarda el inicio de sesión de administrador y el token de API antes de salir de esta pantalla. Luego continúa en {destination}',
  'setup.completion.credentials.passwordLabel': 'Contraseña',
  'setup.completion.credentials.title': 'Credenciales que debes guardar ahora',
  'setup.completion.credentials.usernameLabel': 'Usuario',
  'setup.completion.download.content':
    'Credenciales de Pulse\n==================\nGenerado: {generatedAt}\n\nInicio de sesión web:\n----------\nURL: {baseUrl}\nUsuario: {username}\nContraseña: {password}\n\nToken de API de administrador:\n----------------\n{apiToken}\n\nInfraestructura:\n---------------\n{infrastructureUrl}\n\nUsa Agregar infraestructura para elegir una API de plataforma, Pulse Agent o ambos\npara el primer sistema que Pulse debe supervisar.\n\nGuarda estas credenciales en un lugar seguro.\n',
  'setup.completion.hero.connected.description.agent':
    'Tu cuenta de administrador está lista y Pulse ya recibe telemetría. Abre Infraestructura para revisar el primer sistema. Luego vuelve a Agregar infraestructura cuando quieras otra fuente Pulse Agent o API de plataforma.',
  'setup.completion.hero.connected.description.api':
    'Tu cuenta de administrador está lista y Pulse ya recibe telemetría. Abre Infraestructura para revisar el primer sistema. Luego vuelve a Agregar infraestructura cuando quieras otra API de plataforma o fuente Pulse Agent.',
  'setup.completion.hero.connected.description.both':
    'Tu cuenta de administrador está lista y Pulse ya recibe telemetría. Abre Infraestructura para revisar el primer sistema. Luego vuelve a Agregar infraestructura cuando quieras otra API de plataforma, fuente Agent o ambas.',
  'setup.completion.hero.connected.title': 'Primer sistema supervisado conectado',
  'setup.completion.hero.empty.description':
    'Tu cuenta de administrador está lista. Ahora indica a Pulse qué debe monitorizar: un servidor Proxmox, un NAS, VMware o cualquier equipo Linux, Windows o macOS.',
  'setup.completion.hero.empty.title': 'Conecta tu primer sistema',
  'setup.completion.nextStep.ariaLabel': 'Siguiente paso de configuración',
  'setup.completion.nextStep.badge': 'Siguiente paso recomendado',
  'setup.completion.nextStep.detail.agent':
    'Usa Agregar infraestructura cuando quieras para añadir más equipos o conectar una plataforma como Proxmox a través de su API.',
  'setup.completion.nextStep.detail.api':
    'Usa Agregar infraestructura cuando quieras para conectar más sistemas o instalar Pulse Agent en nodos Proxmox y obtener telemetría local, como temperaturas y datos SMART cuando estén disponibles.',
  'setup.completion.nextStep.detail.both':
    'Usa Agregar infraestructura cuando quieras para conectar más sistemas por API, con el agente o de ambas formas.',
  'setup.completion.nextStep.detail.empty':
    'Conecta Proxmox, TrueNAS o VMware mediante su API, o ejecuta el instalador de Pulse Agent en un equipo independiente. En nodos Proxmox, el agente puede añadir temperaturas locales y datos SMART cuando estén disponibles.',
  'setup.completion.nextStep.label': 'Siguiente paso',
  'setup.completion.nextStep.summary.connected.singular':
    'Abre Infraestructura para revisar tu primer sistema conectado.',
  'setup.completion.nextStep.summary.connected.plural':
    'Abre Infraestructura para revisar tus sistemas conectados.',
  'setup.completion.nextStep.summary.empty':
    'Abre Agregar infraestructura y elige una conexión por API o un equipo en el que instalar Pulse Agent.',
  'setup.completion.nextStep.title.connected': 'Abrir Infraestructura',
  'setup.completion.nextStep.title.empty': 'Agrega el primer sistema que quieres monitorizar',
  'setup.completion.proActivation.action': 'Introducir clave de activación',
  'setup.completion.proActivation.description':
    'Este servidor ejecuta la compilación Pulse Pro sin una licencia activa. Introduce la clave de activación de tu correo de compra para desbloquear las funciones Pro.',
  'setup.completion.proActivation.title': 'Activar Pulse Pro',
  'setup.completion.resource.unknownName': 'Desconocido',
  'setup.completion.simple.title': 'Tu cuenta está lista',
  'setup.completion.simple.description':
    'Guarda estos datos de acceso y después elige qué debe monitorizar Pulse.',
  'setup.completion.simple.credentials': 'Pulse muestra la contraseña y el token solo una vez.',
  'setup.completion.simple.action': 'Elegir qué monitorizar',
  'setup.completion.sourceOptions.agent.description':
    'Ejecuta el instalador en un equipo Linux, Windows o macOS. El agente informa de la telemetría del equipo. Las temperaturas, SMART, Docker y Kubernetes dependen de la compatibilidad del equipo y la configuración.',
  'setup.completion.sourceOptions.agent.title': 'Pulse Agent',
  'setup.completion.sourceOptions.both.description':
    'Conecta Proxmox por API para todo el clúster y añade el agente en nodos donde quieras telemetría local, como temperaturas y datos SMART cuando estén disponibles.',
  'setup.completion.sourceOptions.both.title': 'Usar ambos',
  'setup.completion.sourceOptions.platformApi.description':
    'Proxmox VE, Proxmox Backup Server, Proxmox Mail Gateway, TrueNAS o VMware. Pulse lee VMs, almacenamiento y estado a través de la API de la plataforma.',
  'setup.completion.sourceOptions.platformApi.title': 'Conectar por API',
  'setup.completion.sourceOptions.title': 'Formas de conectar',
  'setup.progress.ariaLabel': 'Progreso de configuración',
  'setup.progress.state.completed': ', completado',
  'setup.progress.state.current': ', actual',
  'setup.progress.stepAriaLabel': 'Paso {index}: {step}{state}',
  'setup.security.action.back': 'Atrás',
  'setup.security.action.createAccount': 'Crear cuenta y continuar',
  'setup.security.action.settingUp': 'Configurando...',
  'setup.security.customPassword': 'Contraseña personalizada',
  'setup.security.description': 'El siguiente paso es elegir la primera fuente de infraestructura.',
  'setup.security.error.passwordMismatch': 'Las contraseñas no coinciden',
  'setup.security.error.passwordRequired': 'Ingresa una contraseña',
  'setup.security.error.passwordTooShort': 'La contraseña debe tener al menos 12 caracteres',
  'setup.security.error.setupFailed': 'La configuración falló: {error}',
  'setup.security.error.telemetryLockedOn':
    'Tu cuenta de administrador se creó. Las estadísticas de uso siguen activadas porque este servidor define PULSE_TELEMETRY=true. Define PULSE_TELEMETRY=false y reinicia Pulse para desactivarlas.',
  'setup.security.error.telemetryDisableFailed':
    'Tu cuenta de administrador se creó, pero las estadísticas de uso no se pudieron desactivar. Puedes desactivarlas en Ajustes → Sistema → General.',
  'setup.security.error.usernameRequired': 'Ingresa un nombre de usuario',
  'setup.security.generatedPasswordHelp':
    'Se generará una contraseña segura de 20 caracteres y se mostrará en la siguiente pantalla.',
  'setup.security.label.confirmPassword': 'Confirmar contraseña',
  'setup.security.label.password': 'Contraseña',
  'setup.security.label.username': 'Usuario',
  'setup.security.minimumPasswordHelp': 'Mínimo 12 caracteres.',
  'setup.security.nextScreen.itemApiToken': 'Un token de API de administrador para automatización',
  'setup.security.nextScreen.itemCredentials': 'Tu usuario y contraseña',
  'setup.security.nextScreen.saveOnce': 'Guárdalos antes de continuar. Se muestran una sola vez.',
  'setup.security.nextScreen.title': 'En la siguiente pantalla',
  'setup.security.passwordMode.autoGenerate': 'Generar automáticamente',
  'setup.security.placeholder.password': 'Contraseña (mínimo 12 caracteres)',
  'setup.security.placeholder.username': 'admin',
  'setup.security.showPassword.hide': 'Ocultar',
  'setup.security.showPassword.show': 'Mostrar',
  'setup.security.telemetry.description':
    'Enviar un pequeño resumen de uso al iniciar y una vez al día para que las funciones y plataformas de las que dependes tengan prioridad. Un fallo de inicio o en tiempo de ejecución también puede enviar un único resumen inmediato de fallo. Contiene conteos y flags de activado/desactivado con un ID de instalación seudónimo rotativo, nunca hostnames, credenciales ni direcciones IP. Nunca se vende ni se comparte, y no está vinculado a una cuenta de Pulse. Puedes cambiarlo en cualquier momento en Ajustes.',
  'setup.security.telemetry.title': 'Estadísticas de uso',
  'setup.security.title': 'Crear tu cuenta de administrador',
  'setup.step.firstSource': 'Primera fuente',
  'setup.step.security': 'Seguridad',
  'setup.step.unlockServer': 'Desbloquear servidor',
  'setup.welcome.telemetryNotice.description':
    'Pulse envía un pequeño resumen de uso al iniciar y una vez al día que muestra qué versiones están desplegadas y qué funciones y plataformas se usan, para que el desarrollo se centre donde Pulse se usa de verdad. Un fallo de inicio o en tiempo de ejecución también puede enviar un único resumen inmediato de fallo. Contiene conteos y flags de activado/desactivado con un ID de instalación seudónimo rotativo, nunca hostnames, credenciales, direcciones IP ni nada que escribas. Nunca se vende, se comparte ni se usa para publicidad, y no está vinculado a una cuenta o licencia de Pulse. Está activado por defecto. Decides en el siguiente paso y puedes cambiarlo en cualquier momento en Ajustes.',
  'setup.welcome.telemetryNotice.title': 'Estadísticas de uso',
  'setup.wizard.ariaLabel': 'Asistente de configuración de Pulse',
  'setup.welcome.action.continueSecurity': 'Continuar a Seguridad',
  'setup.welcome.action.verifyToken': 'Verificar token de bootstrap',
  'setup.welcome.action.verifyingToken': 'Verificando token de bootstrap...',
  'setup.welcome.copyCommandTitle': 'Copiar comando',
  'setup.welcome.deploymentHint.choose':
    'Ejecuta el comando que corresponda a cómo está instalado Pulse. El servidor no revela detalles del despliegue antes de desbloquear la configuración.',
  'setup.welcome.deploymentHint.containerized':
    'Pulse parece ejecutarse en un entorno contenedorizado. Ejecuta el comando desde el host que administra el contenedor para imprimir el token de configuración de un solo uso.',
  'setup.welcome.deploymentHint.direct':
    'Ejecuta el comando directamente en una shell del servidor Pulse para imprimir el token de configuración de un solo uso.',
  'setup.welcome.deploymentHint.dockerNamed':
    'Pulse parece ejecutarse en Docker como contenedor "{containerName}". Ejecuta el comando en el host Docker para imprimir el token de configuración de un solo uso desde ese contenedor.',
  'setup.welcome.deploymentHint.dockerUnnamed':
    'Pulse parece ejecutarse en Docker. Ejecuta el comando en el host Docker y reemplaza <pulse-container> por el nombre del contenedor Pulse en ejecución.',
  'setup.welcome.deploymentHint.lxc':
    'Pulse parece ejecutarse en el contenedor LXC {ctid}. Ejecuta el comando en el host Proxmox para entrar en ese contenedor e imprimir el token de configuración de un solo uso.',
  'setup.welcome.deploymentLabel.containerConsole':
    'Consola del contenedor (Unraid, Portainer, apps de TrueNAS)',
  'setup.welcome.deploymentLabel.containerized': 'Despliegue contenedorizado',
  'setup.welcome.deploymentLabel.direct': 'Instalación directa en host',
  'setup.welcome.deploymentLabel.docker': 'Docker (usa el nombre de tu contenedor si no es pulse)',
  'setup.welcome.deploymentLabel.lxc': 'Contenedor LXC',
  'setup.welcome.error.copyCommandFailed': 'No se pudo copiar el comando',
  'setup.welcome.error.invalidBootstrapToken':
    'Token de bootstrap no válido. Revísalo e inténtalo de nuevo.',
  'setup.welcome.error.missingBootstrapToken': 'Ingresa el token de bootstrap',
  'setup.welcome.error.snapshotPaste':
    'Eso parece el contenido cifrado del archivo .bootstrap_token, no el token de configuración sin procesar. Ejecuta el comando correspondiente y pega la cadena de token que imprime.',
  'setup.welcome.error.tooManyAttempts':
    'Demasiados intentos. Espera 5 minutos e inténtalo de nuevo.',
  'setup.welcome.error.validationUnavailable':
    'Pulse no pudo comprobar el token. Asegúrate de que Pulse esté en ejecución, recarga esta página e inténtalo de nuevo.',
  'setup.welcome.hero.coverage':
    'Conecta una API de plataforma, instala Pulse Agent o usa ambos para cobertura completa.',
  'setup.welcome.hero.step.admin': 'Crear la cuenta de administrador',
  'setup.welcome.hero.step.source': 'Elegir la primera fuente',
  'setup.welcome.hero.step.unlock': 'Desbloquear este servidor Pulse',
  'setup.welcome.hero.stepsIntro': 'Tres pasos:',
  'setup.welcome.hero.stepsThen': 'luego',
  'setup.welcome.hero.title': 'Bienvenido a Pulse',
  'setup.welcome.placeholder.bootstrapToken': 'Pega tu token de bootstrap',
  'setup.welcome.simple.intro': 'Primero, demuestra que este servidor es tuyo.',
  'setup.welcome.simple.choose': '¿Cómo está instalado Pulse?',
  'setup.welcome.simple.direct': 'En el servidor',
  'setup.welcome.simple.console': 'App de contenedor',
  'setup.welcome.simple.run':
    'Ejecuta este comando. Muestra un código de configuración después de «Token:». Pégalo abajo.',
  'setup.welcome.simple.code': 'Código de configuración',
  'setup.welcome.simple.verify': 'Continuar',
  'setup.welcome.simple.verifying': 'Comprobando...',
  'setup.welcome.simple.missing': 'Pega primero el código de configuración.',
  'setup.welcome.simple.invalid':
    'Ese código no ha funcionado. Ejecuta el comando otra vez y copia todo lo que sigue a «Token:».',
  'setup.welcome.simple.snapshot':
    'Eso es el contenido de un archivo, no el código. Ejecuta el comando de arriba y copia lo que sigue a «Token:».',
  'setup.welcome.simple.unavailable':
    'Pulse no pudo comprobar el código. Asegúrate de que Pulse esté en ejecución, recarga la página e inténtalo de nuevo.',
  'setup.welcome.simple.usage':
    'Pulse envía un pequeño resumen de uso una vez al día. Puedes desactivarlo en Ajustes.',
  'setup.welcome.success.commandCopied': 'Comando copiado al portapapeles',
  'setup.welcome.telemetryNotice.detailsLink': 'Detalles completos',
  'setup.welcome.tokenHelp.afterVerify':
    'Después de que Pulse verifique este token, el siguiente paso es crear la cuenta de administrador para este servidor.',
  'setup.welcome.tokenHelp.docker':
    'Este token de bootstrap de un solo uso solo desbloquea la configuración inicial. Ejecuta el comando anterior y pega la cadena de token que imprime. Después de la verificación, crearás la cuenta de administrador y Pulse generará el token de API de larga duración por separado.',
  'setup.welcome.tokenHelp.host':
    'Este token de bootstrap de un solo uso solo desbloquea la configuración inicial en este servidor Pulse. Ejecuta el comando anterior y pega la cadena de token que imprime. No es tu contraseña de administrador ni el token de API que usarás después de la configuración.',
  'setup.welcome.tokenHelp.generic':
    'Este token de bootstrap de un solo uso solo desbloquea la configuración inicial en este servidor Pulse. Ejecuta el comando correspondiente y pega la cadena que imprime. No es tu contraseña de administrador ni un token de API de larga duración.',
  'setup.welcome.tokenHelp.title': 'Qué hace este token',
  'setup.welcome.unlockTitle': 'Desbloquear configuración',
  'settings.general.appearance.title': 'Apariencia',
  'settings.general.fullWidth.description':
    'Expande el contenido para usar todo el ancho disponible en monitores grandes.',
  'settings.general.fullWidth.title': 'Modo de ancho completo',
  'settings.general.docker.envHint': 'También se puede definir mediante variable de entorno:',
  'settings.general.docker.section.description':
    'Controla cómo aparecen las acciones de actualización de {sourceLabel} en Pulse.',
  'settings.general.docker.section.title': 'Actualizaciones de {sourceLabel}',
  'settings.general.docker.toggle.description':
    'Oculta las acciones "Update" de {sourceLabel}. Las actualizaciones disponibles siguen visibles.',
  'settings.general.docker.toggle.title': 'Ocultar botones de actualización',
  'settings.general.guestDocker.section.title': 'Docker en LXCs de Proxmox',
  'settings.general.guestDocker.section.description':
    'Descubre contenedores Docker dentro de invitados LXC de Proxmox sin instalar un agente en cada invitado.',
  'settings.general.guestDocker.toggle.title': 'Descubrir Docker en invitados LXC',
  'settings.general.guestDocker.toggle.summary':
    'Solo lista los contenedores y su uso. Pulse revisa cada invitado con pct exec mediante el agente del nodo.',
  'settings.general.guestDocker.toggle.description':
    'Cuando está activado, Pulse ejecuta comprobaciones acotadas con pct exec a través de los agentes de nodo Proxmox conectados para encontrar Docker dentro de los invitados LXC y listar sus contenedores. Los invitados que ya informan mediante su propio agente se omiten, y Pulse solo recopila la lista de contenedores y sus estadísticas de uso — sin detalles de inspect, entorno, montajes, comandos ni procesos.',
  'settings.general.guestDocker.requirements':
    'Requiere un agente de Pulse en el nodo Proxmox con la ejecución de comandos habilitada. Solo administradores.',
  'settings.general.language.ariaLabel': 'Idioma de la app',
  'settings.general.language.description':
    'Usa este idioma para la interfaz de la app. Los comandos, nombres de recursos y campos API no cambian.',
  'settings.general.language.title': 'Idioma',
  'settings.general.monitoringCadence.current': 'Cadencia actual: {seconds} segundos ({duration})',
  'settings.general.monitoringCadence.custom.description':
    'Introduce segundos ({min}-{max}). Se aplica a todos los clusters.',
  'settings.general.monitoringCadence.custom.title': 'Intervalo de sondeo personalizado',
  'settings.general.monitoringCadence.description':
    'Los intervalos más cortos usan más API y CPU en cada nodo.',
  'settings.general.monitoringCadence.duration.minute': '{count} minuto',
  'settings.general.monitoringCadence.duration.minutes': '{count} minutos',
  'settings.general.monitoringCadence.duration.underMinute': 'menos de un minuto',
  'settings.general.monitoringCadence.envLocked':
    'Administrado mediante variable de entorno {envVar}.',
  'settings.general.monitoringCadence.preset.balanced': 'Equilibrado ({duration})',
  'settings.general.monitoringCadence.preset.custom': 'Personalizado',
  'settings.general.monitoringCadence.preset.low': 'Bajo ({duration})',
  'settings.general.monitoringCadence.preset.realtime': 'Tiempo real ({duration})',
  'settings.general.monitoringCadence.preset.veryLow': 'Muy bajo ({duration})',
  'settings.general.monitoringCadence.section.description':
    'Controla con qué frecuencia Pulse sondea nodos de Proxmox VE.',
  'settings.general.monitoringCadence.section.title': 'Cadencia de supervisión',
  'settings.general.telemetry.summary':
    'Pulse envía un resumen de uso al iniciar, una vez al día y tras un fallo: un ID de instalación rotativo, versión, plataforma, conteos y uso de funciones, conservados hasta 90 días. Nunca incluye nombres, direcciones ni credenciales. Desactívalo con este interruptor.',
  'settings.general.telemetry.description':
    'Ayuda a mejorar Pulse compartiendo un resumen de uso al iniciar y una vez al día. Un fallo de inicio o en tiempo de ejecución también puede enviar un único resumen inmediato de fallo mientras la telemetría esté activada. Vista previa del payload muestra los campos que Pulse enviaría (con un ID de instalación ilustrativo cuando no hay un ID de instalación válido y no caducado disponible): un ID de instalación seudónimo rotativo, identidad de versión normalizada, plataforma de ejecución, categorías generales de método de despliegue y ciclo de vida, conteos agregados de recursos y resultados, flags generales de funciones, contadores sin contenido de uso de Patrol, Assistant y API de capacidades, y cuatro conteos de adopción del historial de cargas de trabajo deduplicados por sesión. Nunca incluye hostnames, credenciales, identificadores de infraestructura, URLs, rutas, configuración regional, eventos del navegador, datos de clickstream, prompts, mensajes de chat, texto de comandos, salida de acciones, valores de tokens, nombres, direcciones de email ni direcciones IP. Nunca se vende, se comparte con nadie ni se usa para publicidad, y no está vinculado a una cuenta o licencia de Pulse. Las filas de telemetría se conservan hasta 90 días, y las direcciones IP de las solicitudes se usan solo transitoriamente para rate limiting y no se guardan en filas de telemetría.',
  'settings.general.temperature.description': 'Muestra temperaturas en Celsius o Fahrenheit.',
  'settings.general.temperature.title': 'Unidad de temperatura',
  'settings.general.telemetry.copyJson': 'Copiar JSON',
  'settings.general.telemetry.disabledPreview':
    'La telemetría está desactivada. Esta vista previa muestra los campos y recuentos actuales que Pulse enviaría si la activas, usando un ID de instalación ilustrativo cuando no hay un ID de instalación válido y no caducado disponible.',
  'settings.general.telemetry.fullDetails': 'Detalles completos',
  'settings.general.telemetry.payloadAriaLabel': 'Vista previa del payload de telemetría',
  'settings.general.telemetry.payloadTitle': 'Payload de heartbeat actual',
  'settings.general.telemetry.previewPayload': 'Vista previa del payload',
  'settings.general.telemetry.refreshPayload': 'Actualizar payload',
  'settings.general.telemetry.resetId': 'Restablecer ID',
  'settings.general.telemetry.section.description':
    'Controla la telemetría de uso saliente de esta instancia de Pulse.',
  'settings.general.telemetry.section.title': 'Datos de uso y privacidad',
  'settings.general.telemetry.title': 'Telemetría de uso saliente',
  'settings.general.theme.description': 'Elige claro, oscuro o sincroniza con el tema del sistema.',
  'settings.general.theme.option.dark': 'Oscuro',
  'settings.general.theme.option.light': 'Claro',
  'settings.general.theme.option.system': 'Sistema',
  'settings.general.theme.title': 'Preferencia de tema',
  'settings.header.api.description':
    'Genera y administra tokens de Pulse con alcance limitado para agentes, automatización e integraciones externas.',
  'settings.header.api.title': 'Acceso API',
  'settings.header.infrastructure.description':
    'Agrega, descubre y verifica la infraestructura que Pulse supervisa.',
  'settings.header.infrastructure.readOnlyDescription':
    'Revisa los sistemas principales supervisados y el estado de informes. Los cambios de configuración no están disponibles en esta sesión de solo lectura.',
  'settings.header.infrastructure.title': 'Infraestructura',
  'settings.header.monitoringAvailability.description':
    'Supervisa dispositivos y servicios solo por endpoint con pruebas ping, TCP y HTTP.',
  'settings.header.monitoringAvailability.title': 'Comprobaciones de disponibilidad',
  'settings.header.organizationAccess.description':
    'Administra invitaciones, roles de miembros y transferencias de propiedad de la organización.',
  'settings.header.organizationAccess.title': 'Acceso de organización',
  'settings.header.organizationBilling.description':
    'Revisa el plan de la organización, las políticas de uso aplicables y el estado de suscripción para acceso de pago.',
  'settings.header.organizationBilling.title': 'Facturación y uso',
  'settings.header.organizationBillingAdmin.description':
    'Revisa y administra el estado de facturación de todos los tenants (solo modo alojado).',
  'settings.header.organizationBillingAdmin.title': 'Admin de facturación',
  'settings.header.organizationOverview.description':
    'Revisa metadatos, alcance de miembros y propiedad de la organización.',
  'settings.header.organizationOverview.title': 'Resumen de organización',
  'settings.header.organizationSharing.description':
    'Comparte recursos entre organizaciones con acceso delimitado.',
  'settings.header.organizationSharing.title': 'Uso compartido de organización',
  'settings.header.securityAudit.description':
    'Consulta eventos de seguridad, intentos de inicio de sesión y cambios de configuración.',
  'settings.header.securityAudit.title': 'Registro de auditoría',
  'settings.header.securityAuth.description':
    'Administra autenticación con contraseña y rotación de credenciales.',
  'settings.header.securityAuth.title': 'Autenticación',
  'settings.header.securityDataHandling.description':
    'Consulta qué detalles de recursos supervisados se pueden resumir, deben quedarse locales o están redactados.',
  'settings.header.securityDataHandling.title': 'Privacidad de recursos',
  'settings.header.securityOverview.description':
    'Consulta tu postura de seguridad de un vistazo y supervisa el estado de autenticación.',
  'settings.header.securityOverview.title': 'Resumen de seguridad',
  'settings.header.securityRoles.description':
    'Define roles personalizados y administra permisos granulares para usuarios y tokens.',
  'settings.header.securityRoles.title': 'Roles',
  'settings.header.securitySso.description': 'Configura proveedores de identidad OIDC y SAML.',
  'settings.header.securitySso.title': 'Proveedores de inicio de sesión único',
  'settings.header.securityUsers.description':
    'Asigna roles a usuarios y consulta permisos efectivos en tu infraestructura.',
  'settings.header.securityUsers.title': 'Acceso de usuarios',
  'settings.header.securityWebhooks.description':
    'Configura la entrega en tiempo real de eventos de auditoría a sistemas externos.',
  'settings.header.securityWebhooks.title': 'Webhooks de auditoría',
  'settings.header.systemAi.description':
    'Configura proveedores, modelos predeterminados, salud de proveedores, presupuesto y uso para Pulse Intelligence.',
  'settings.header.systemAi.title': 'Proveedores y modelos',
  'settings.header.systemAiAgents.description':
    'Conecta Claude Code, Codex y otros clientes MCP con las herramientas gobernadas de Pulse.',
  'settings.header.systemAiAgents.title': 'Agentes externos',
  'settings.header.systemAiPatrol.description':
    'Configura cuándo se ejecuta Patrol, qué lo inicia y qué modelo usa.',
  'settings.header.systemAiPatrol.title': 'Patrol',
  'settings.header.systemBilling.description':
    'Plan, licencia y modo de Patrol para esta instancia.',
  'settings.header.systemBilling.title': 'Planes y facturación',
  'settings.header.systemGeneral.description':
    'Administra apariencia, diseño y cadencia predeterminada de supervisión.',
  'settings.header.systemGeneral.title': 'General',
  'settings.header.systemNetwork.description':
    'Configura la URL pública, CORS, inserción y límites de red para webhooks.',
  'settings.header.systemNetwork.title': 'Red',
  'settings.header.systemRecovery.description':
    'Administra sondeos de copias/snapshots y flujos de exportación e importación de configuración.',
  'settings.header.systemRecovery.title': 'Recuperación',
  'settings.header.systemCloudCompanion.description':
    'Configura alertas externas de caída y acceso remoto desde el navegador sin abrir puertos.',
  'settings.header.systemCloudCompanion.title': 'Cloud Companion',
  'settings.header.systemRelay.description':
    'Conecta los dispositivos Pulse Mobile emparejados con esta instancia. Pulse Mobile se retirará el 31 de marzo de 2027 y los teléfonos emparejados seguirán funcionando hasta entonces.',
  'settings.header.systemRelay.title': 'Pulse Mobile',
  'settings.header.systemUpdates.description':
    'Busca nuevas versiones de Pulse, elige un canal de actualización y administra las actualizaciones automáticas. Las actualizaciones de agentes permanecen en Infraestructura.',
  'settings.header.systemUpdates.title': 'Actualizaciones',
  'settings.header.supportDiagnostics.description':
    'Ejecuta comprobaciones de salud, valida conectividad y exporta snapshots de resolución de problemas.',
  'settings.header.supportDiagnostics.title': 'Diagnóstico y salud',
  'settings.header.supportLogs.description':
    'Consulta en vivo lo que Pulse registra y descarga un paquete de soporte.',
  'settings.header.supportLogs.title': 'Logs del sistema',
  'settings.header.supportReporting.description':
    'Exporta datos de inventario y genera informes de rendimiento.',
  'settings.header.supportReporting.title': 'Datos e informes',
  'settings.nav.group.infrastructure': 'Infraestructura',
  'settings.nav.group.monitoring': 'Supervisión',
  'settings.nav.group.organization': 'Organización',
  'settings.nav.group.pulseIntelligence': 'Pulse Intelligence',
  'settings.nav.group.security': 'Seguridad',
  'settings.nav.group.support': 'Soporte',
  'settings.nav.group.system': 'Sistema',
  'settings.nav.item.apiAccess': 'Acceso API',
  'settings.nav.item.auditLog': 'Registro de auditoría',
  'settings.nav.item.auditWebhooks': 'Webhooks de auditoría',
  'settings.nav.item.authentication': 'Autenticación',
  'settings.nav.item.availabilityChecks': 'Comprobaciones de disponibilidad',
  'settings.nav.item.billing': 'Facturación',
  'settings.nav.item.billingAdmin': 'Admin de facturación',
  'settings.nav.item.dataReports': 'Datos e informes',
  'settings.nav.item.diagnosticsHealth': 'Diagnóstico y salud',
  'settings.nav.item.externalAgents': 'Agentes externos',
  'settings.nav.item.general': 'General',
  'settings.nav.item.infrastructure': 'Infraestructura',
  'settings.nav.item.network': 'Red',
  'settings.nav.item.organizationAccess': 'Acceso',
  'settings.nav.item.organizationOverview': 'Resumen',
  'settings.nav.item.patrol': 'Patrol',
  'settings.nav.item.plans': 'Planes y facturación',
  'settings.nav.item.providerModels': 'Proveedores y modelos',
  'settings.nav.item.recovery': 'Recuperación',
  'settings.nav.item.cloudCompanion': 'Cloud Companion',
  'settings.nav.item.remoteAccess': 'Pulse Mobile',
  'settings.nav.item.resourcePrivacy': 'Privacidad de recursos',
  'settings.nav.item.roles': 'Roles',
  'settings.nav.item.securityOverview': 'Resumen de seguridad',
  'settings.nav.item.sharing': 'Uso compartido',
  'settings.nav.item.singleSignOn': 'Inicio de sesión único',
  'settings.nav.item.systemLogs': 'Logs del sistema',
  'settings.nav.item.updates': 'Actualizaciones',
  'settings.nav.item.users': 'Usuarios',
  'settings.shell.collapseSidebarLabel': 'Contraer navegación de ajustes',
  'settings.shell.configurationLoading': 'Cargando configuración...',
  'settings.shell.discardLabel': 'Descartar',
  'settings.shell.leaveConfirmation':
    'Tienes cambios sin guardar que se perderán. ¿Descartar los cambios y salir?',
  'settings.shell.expandSidebarLabel': 'Expandir navegación de ajustes',
  'settings.shell.loading': 'Cargando ajustes...',
  'settings.shell.mobileBackLabel': 'Ajustes',
  'settings.shell.mobileCloseLabel': 'Cerrar navegación de ajustes',
  'settings.shell.navigationAriaLabel': 'Navegación de ajustes',
  'settings.shell.navigationTitle': 'Ajustes',
  'settings.shell.saveChangesLabel': 'Guardar cambios',
  'settings.shell.searchEmpty': 'No se encontraron ajustes para "{query}"',
  'settings.shell.searchPlaceholder': 'Buscar ajustes...',
  'settings.shell.showAll': 'Mostrar todos los ajustes',
  'settings.shell.showFewer': 'Mostrar menos ajustes',
  'settings.shell.unsavedDescription': 'Tus cambios se perderán si sales.',
  'settings.shell.unsavedTitle': 'Cambios sin guardar',
} as const satisfies Partial<I18nCatalog>;
