<script lang="ts">
	import { Btn } from '#lib/ui/index.ts';
	import type { IconName } from '#lib/ui/icons.ts';
	import AskSheet, { type AskSpec } from './AskSheet.svelte';

	interface Props extends AskSpec {
		label: string;
		icon?: IconName;
	}
	// A button that asks for a few values and posts them.
	let { label, icon, ...spec }: Props = $props();
	let asking = $state.raw<AskSpec>();
	const show = () => (asking = { ...spec });
</script>

{#if icon}<Btn plain {icon} {label} onclick={show} />{:else}<Btn onclick={show}>{label}</Btn>{/if}
<AskSheet bind:spec={asking} />
