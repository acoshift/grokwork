<script lang="ts">
	import { withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { Btn, Section, State } from '#lib/ui/index.ts';
	let { title, url, query, running }: { title: string; url: string; query: Query; running?: boolean } = $props();
	let full = $state(false);
	// Deploy steps and Actions jobs name the same two fields differently.
	const log = new Resource<{ log?: string; clipped?: boolean; jobLog?: string; jobLogClipped?: boolean }>(() => withQuery(url, { ...query, full }), { poll: () => (running ? 2500 : 0) });
	const text = $derived(log.data?.jobLog ?? log.data?.log ?? '');
	const clipped = $derived(log.data?.clipped || log.data?.jobLogClipped);

	let box = $state<HTMLPreElement>();
	let follow = true;
	$effect(() => {
		void text;
		if (box && follow) box.scrollTop = box.scrollHeight;
	});
</script>

<Section title="Log: {title}" foot={clipped ? 'Showing the end of the log.' : undefined}>
	{#snippet actions()}{#if log.data?.clipped && !full}<Btn onclick={() => (full = true)}>Show all</Btn>{/if}{/snippet}
	<State of={log}>
		{#snippet children()}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre bind:this={box} tabindex="0" role="region" aria-label="Log" onscroll={(ev) => (follow = ev.currentTarget.scrollHeight - ev.currentTarget.scrollTop - ev.currentTarget.clientHeight < 30)}>{text || (running ? 'Waiting for output…' : 'No output.')}</pre>
		{/snippet}
	</State>
</Section>

<style>
	pre {
		max-height: 62dvh;
		padding: 12px 16px;
		overflow: auto;
		background: light-dark(#1c1c1e, #111113);
		color: #e8e8ea;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 18px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	:global([data-ui='mac']) pre {
		margin-top: 10px;
		border-radius: 8px;
	}
</style>
