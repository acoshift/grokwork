<script lang="ts">
	// The sign of Grok Work: one slash, as in the rows.
	let { size = 22 }: { size?: number } = $props();
	const id = $props.id();
</script>

<svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true">
	<clipPath {id}><rect width="32" height="32" rx="9.7" /></clipPath>
	<g clip-path="url(#{id})"><rect width="32" height="32" fill="var(--ink)" /><path d="M25.3-8H30L7.6 40H2.9Z" fill="var(--bg)" /></g>
</svg>
