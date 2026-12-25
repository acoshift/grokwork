<script lang="ts">
	import type { Snippet } from 'svelte';
	import Btn from './Btn.svelte';
	import { act } from './dialogs.svelte';
	import Sheet from './Sheet.svelte';
	// A sheet that does one thing: closes when it worked, and stays open with
	// what was typed when it did not.
	interface Props {
		title: string;
		open?: boolean;
		ok: string;
		note?: string;
		disabled?: boolean;
		done?: string;
		submit: () => Promise<unknown>;
		children: Snippet;
	}
	let { title, open = $bindable(false), ok, note, disabled, done, submit, children }: Props = $props();
	let busy = $state(false);
	const id = $props.id();
	async function onsubmit(ev: SubmitEvent) {
		ev.preventDefault();
		if (busy || disabled) return;
		busy = true;
		if (await act(submit, done)) open = false;
		busy = false;
	}
</script>

<Sheet {title} bind:open>
	<form {id} {onsubmit}>
		{#if note}<p>{note}</p>{/if}
		{@render children()}
	</form>
	{#snippet footer()}
		<Btn onclick={() => (open = false)}>Not now</Btn>
		<Btn primary type="submit" form={id} {busy} {disabled}>{ok}</Btn>
	{/snippet}
</Sheet>

<style>
	form {
		display: contents;
	}
	p {
		color: var(--sec);
	}
</style>
