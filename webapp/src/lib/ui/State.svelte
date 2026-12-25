<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';
	import type { Resource } from '#lib/query.svelte.ts';
	import Btn from './Btn.svelte';
	import Spinner from './Spinner.svelte';
	// Loading, error, and content for one read.
	let { of, children }: { of: Resource<T>; children: Snippet<[T]> } = $props();
	// Most reads finish before a spinner would be anything but a flash.
	let late = $state(false);
	$effect(() => {
		if (of.data !== undefined || of.error) return;
		const t = setTimeout(() => (late = true), 200);
		return () => {
			clearTimeout(t);
			late = false;
		};
	});
</script>

{#if of.data !== undefined}
	{#if of.error}<p class="stale" role="status">{of.error}</p>{/if}
	{@render children(of.data)}
{:else if of.error}
	<div class="box">
		<p>{of.error}</p>
		<Btn onclick={of.reload}>Try again</Btn>
	</div>
{:else}
	<div class="box">{#if late}<Spinner size={24} />{/if}</div>
{/if}

<style>
	.box {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 14px;
		min-height: 200px;
		padding: 24px;
		text-align: center;
		color: var(--sec);
	}
	.stale {
		padding: 10px 16px;
		color: var(--red);
	}
</style>
