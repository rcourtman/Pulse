import type { Component, JSX } from 'solid-js';
import { DockerSplitText } from './DockerSplitText';
import { splitDockerImageReference } from './dockerImageReference';

/**
 * An image reference in a narrow cell. References that share a registry and
 * namespace (ghcr.io/pulse-demo/…, lscr.io/linuxserver/…) differ only in the
 * repository name and tag at the end, so the head truncates and the tail stays
 * visible: ghcr.io/pul…backup-coordinator:2026.04.
 */
export const DockerImageReferenceText: Component<{ reference: string; class?: string }> = (
  props,
) => (
  <DockerSplitText
    text={props.reference}
    parts={splitDockerImageReference(props.reference)}
    class={props.class}
    headClass="text-muted"
    data-docker-image-reference
    tailProps={{ 'data-docker-image-reference-tail': '' } as JSX.HTMLAttributes<HTMLSpanElement>}
  />
);

export default DockerImageReferenceText;
