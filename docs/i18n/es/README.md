# Primeros pasos con Pulse en español

Esta página es la entrada en español para instalación, primer inicio de sesión y
elección de plan. La documentación completa y canónica sigue estando en la
documentación en inglés en [docs/README.md](../../README.md). Los comandos,
nombres de imágenes, claves de configuración, claves de activación y rutas de
la interfaz se conservan sin traducir de forma intencional.

## ¿Qué es Pulse?

Pulse es un workspace de monitoreo para Proxmox, Docker, Kubernetes, TrueNAS e
infraestructura relacionada, autohospedado o alojado en **Pulse Cloud**.
Community incluye gratis el monitoreo principal, historial de 90 días, SSO y
Pulse Patrol en modo solo observación con tu propio proveedor o modelo local.
Pro añade análisis de causa raíz de Patrol, flujos de remediación seguros,
RBAC (hasta 3 puestos de equipo), audit logging, informes y perfiles
centralizados de agentes. Business incluye todas las funciones de Pro sin tope
de puestos para equipos y personalización de marca en la aplicación y los
informes PDF. Para proveedores de servicios gestionados, **MSP** ofrece
workspaces aislados por cliente tanto autohospedados como gestionados mediante
**Pulse Cloud hosted MSP** ([guía MSP](../../MSP.md)).

Relay ya no se vende. Los suscriptores actuales de Relay reciben funciones Pro
al precio actual mientras continúe su suscripción. Los teléfonos ya emparejados
siguen funcionando hasta el **31 de marzo de 2027**. Relay conecta la app,
no la interfaz web. Para acceder a la interfaz web fuera de casa, usa tu propia
VPN o un túnel. Para alertas en el teléfono, añade un destino de ntfy, Gotify o
Pushover y abre Pulse en el navegador de tu teléfono.

## Clientes de pago Relay, Pro, Business, MSP y legacy

Los assets de GitHub Releases y la imagen pública de Docker `rcourtman/pulse`
son builds Community. Activa tu licencia en
**Settings → System → Plans & Billing** (**Plan** → **Enter a license key**) para desbloquear funciones Pro, Business o MSP.

Estos builds Community no incluyen los hooks privados de runtime de Pulse Pro
para Audit Log, Audit Webhooks, RBAC y governed remediation. Tras activar la
licencia, las instalaciones compatibles en systemd y Proxmox LXC muestran
**Switch this install to Pulse Pro** (**Switch to Pulse Pro**) en
**Settings → System → Plans & Billing** para cambiar en el sitio con descarga
firmada. Las instalaciones en Docker muestran **Switch this container to Pulse
Pro** con una secuencia guiada: primero iniciar sesión en el registro privado
de Pro, luego guardar `PULSE_IMAGE` fijado por digest en el archivo `.env`
junto a `docker-compose.yml` (para que un `docker compose up -d` posterior no
vuelva a Community), y después descargar la imagen y recrear el contenedor. Las instalaciones preview (`beta`/`rc`) resuelven automáticamente el canal
preview (`rc`) correspondiente de Pulse Pro. Consulta
[Switching from Community to the Pulse Pro Runtime](../../AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime).
Para la descarga manual, usa
<https://pulserelay.pro/download.html> con una **v6 activation key**. Una v6
activation key empieza con `ppk_live_`. Una clave v5 o legacy no es una
activation key `ppk_live_` y no funcionará en esa página de descarga.

## Inicio rápido: Proxmox LXC

Si usas Proxmox VE, el instalador LXC oficial es el camino más nativo de Pulse.
Instala el servidor Pulse. Ejecuta este bloque como root en la shell de tu host Proxmox: verifica el
instalador firmado y solo entonces lo ejecuta:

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

Pega el bloque completo: si falla una descarga o la verificación de firma, el
instalador no se ejecuta. No ejecutes el último comando por separado para omitir
un fallo.

Las instalaciones de agentes y las actualizaciones de agentes de v5 a v6 usan
el comando que Pulse genera en **Settings → Infrastructure → Install on a
host**. Ese comando se sirve desde tu servidor Pulse en `/install.sh`.

## Inicio rápido: Docker

Para entornos en contenedores o pruebas, puedes iniciar Pulse directamente con
Docker:

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.11.1
```

Continúa con el [primer inicio de sesión](#primer-inicio-de-sesión).

Con Docker Compose, el mismo archivo puede servir para imágenes Community y
Pro privadas si usa la variable `PULSE_IMAGE`:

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

Deja `PULSE_AUTH_USER` y `PULSE_AUTH_PASS` sin configurar en una instalación
nueva y completa el primer acceso con el token de arranque. No uses una
contraseña de ejemplo compartida. Para una configuración automatizada, usa
una fuente privada de credenciales gestionada por el despliegue; consulta
[Configuration](../../CONFIGURATION.md#private-docker-authentication-file).
No pongas contraseñas en argumentos de comandos ni en un archivo Compose
compartido. Un administrador de Docker aún puede leer las credenciales en el
entorno del contenedor, aunque Pulse las convierta en hash para la autenticación.

## Primer inicio de sesión

En el primer arranque debes recuperar un **Bootstrap Token** y usarlo para
crear la cuenta administradora.

| Plataforma | Comando |
|---|---|
| Docker | `docker exec pulse /app/pulse bootstrap-token` |
| Kubernetes | `kubectl exec -it <pod> -- /app/pulse bootstrap-token` |
| Systemd | `sudo pulse bootstrap-token` |
| Proxmox LXC (en el host Proxmox) | `pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token` |

Si Pulse está instalado en el namespace `pulse` de Kubernetes, añade `-n pulse`
después de `kubectl`. `kubectl -n pulse get pods` muestra el nombre del pod. En
interfaces de Docker como Unraid, Portainer o TrueNAS, abre la consola del
contenedor de Pulse y ejecuta `/app/pulse bootstrap-token`.

Pega la cadena de token que imprime el comando. No pegues directamente el
contenido del archivo `.bootstrap_token`. En v6 ese archivo puede contener un
snapshot JSON cifrado en vez del token utilizable para la configuración.

1. Abre `http://<your-ip>:7655`. Con Proxmox LXC, usa la dirección del
   contenedor, no la del host Proxmox. Para Kubernetes sin ingress, consulta
   [Installation Guide](../../INSTALL.md#step-2-create-admin-account).
2. Pega el **Bootstrap Token** y confírmalo.
3. Crea la cuenta administradora: deja que Pulse genere una contraseña o elige
   una de al menos 12 caracteres.
4. Guarda el usuario, la contraseña y el token de API de administrador. Pulse
   solo los muestra una vez. El token da acceso completo de administrador: no lo
   uses para los agentes.
5. Conecta tu primer sistema en **Settings → Infrastructure**.
6. En **Alerts**, configura un destino y activa el envío. **Una instalación nueva
   no envía ninguna notificación hasta entonces.**
7. Abre **Settings → Infrastructure → Install on a host** si quieres instalar
   el unified agent en hosts.

Para Proxmox, empieza con monitoreo API-only si el inventario, estado de nodo,
estado de VMs/contenedores y métricas de storage son suficientes. Usa agentes
para visibilidad de Docker/Podman dentro de invitados, datos SMART/temperatura
del host, detalle local de ZFS/Ceph/mdadm u otra telemetría que requiera acceso
local al host.

### Proxmox: seguridad durante las copias de seguridad

**API-only no significa sin agente de invitado.** Las consultas de sistemas de
archivos y memoria de las VMs mediante QEMU Guest Agent pueden compartir el
canal de las copias de seguridad con congelación de sistemas de archivos. Los
permisos de solo lectura no demuestran que la copia sea segura. Durante una
copia, congelación/descongelación o un incidente con un invitado que no responde,
no añadas permisos, instales o reinicies agentes ni envíes consultas manuales al
agente de invitado.

Para instalaciones afectadas, sigue la
[precaución de seguridad para copias](../../VM_DISK_MONITORING.md#backup-safety)
en inglés **antes de una copia programada con congelación**. Tiene en cuenta
el servidor Pulse y los actualizadores automáticos, no solo el agente de invitado.
No es un procedimiento de recuperación de un incidente en curso. Detener Pulse
no cancela las consultas ya enviadas al agente de invitado. **Mientras Pulse
está detenido, no hay monitoreo ni alertas de Pulse**; dispón de monitoreo
independiente.

Un resultado **OK** de la copia no demuestra que el invitado se haya
descongelado. Mantén Pulse en pausa hasta que termine la copia y comprobaciones
independientes **posteriores a su finalización**, sin Pulse ni QEMU Guest Agent,
confirmen los tres puntos:

1. Los sistemas de archivos se han descongelado.
2. Escrituras recientes y correctas de las cargas de trabajo en **cada sistema de archivos incluido en la copia**.
3. Las cargas de trabajo funcionan.

Si falta una comprobación o falla, mantén la pausa y usa el procedimiento de
recuperación de la plataforma. Una conexión a la consola o una lectura correcta
no basta. Solo después de todas las comprobaciones, restaura únicamente los
servicios y temporizadores que **estaban activos antes de la pausa**; un estado
anterior desconocido no autoriza su inicio. No borres bloqueos de copias ni
desactives la congelación para probar un problema de monitoreo.

## Siguientes pasos

- [Installation Guide](../../INSTALL.md) para rutas completas de instalación.
- [Configuration](../../CONFIGURATION.md) para autenticación, notificaciones y
  ajustes del sistema.
- [Troubleshooting](../../TROUBLESHOOTING.md) para logs y problemas comunes,
  incluyendo [Stalled dashboard or stale readings](../../TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled),
  [Platform stale-reading banners](../../UNIFIED_RESOURCES.md#platform-stale-reading-banners),
  [Saved settings access](../../TROUBLESHOOTING.md#signed-in-but-saved-infrastructure-settings-are-unavailable),
  [Agent reinstall token conflict](../../UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked),
  [Un-muting a PBS server](../../PBS.md#un-muting-an-api-only-pbs-server),
  [Missing TrueNAS readings](../../TRUENAS.md#stale-truenas-data)
  y [Missing alert notifications](../../TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).
- [Agent Security](../../AGENT_SECURITY.md) para privilegios de agentes,
  opciones Proxmox API-only y verificación de firmas.
- [Plans and entitlements](../../PULSE_PRO.md) para Community, Pro, Business,
  Relay, Cloud y MSP ([guía MSP](../../MSP.md)).
