<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { Btn, Sheet } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	// Copies the full address of a page here, to send to someone.
	// bare draws no button: a menu calls copy.
	let { to, bare }: { /** The page's path, without a query. */ to: string; bare?: boolean } = $props();

	// The server's public address is the one the team can open and sign in at. This
	// window may be on a local one.
	const link = $derived((/^https?:\/\//i.test(me.who?.publicBaseURL ?? '') ? me.who!.publicBaseURL! : location.origin) + to);
	let failed = $state(false);

	// Safari copies only while it handles the tap, so nothing may be awaited before
	// writeText. Without https there is no clipboard at all.
	export async function copy() {
		try {
			await navigator.clipboard.writeText(link);
			dialogs.say('Link copied.');
		} catch {
			failed = true;
		}
	}
</script>

{#if bare}{:else if device.phone}<Btn icon="copy" label="Copy link" onclick={copy} />{:else}<Btn icon="copy" onclick={copy}>Copy link</Btn>{/if}

<Sheet title="Couldn’t copy the link" bind:open={failed}>
	<p>Select the address and copy it yourself.</p>
	<p class="mono address">{link}</p>
	{#snippet footer()}<Btn onclick={() => (failed = false)}>Done</Btn>{/snippet}
</Sheet>

<style>
	.address {
		overflow-wrap: anywhere;
		-webkit-user-select: all;
		user-select: all;
	}
</style>
