<script lang="ts">
	import { withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { Btn, KV, Section, State } from '#lib/ui/index.ts';
	let { title, url, query, running, href }: { title: string; url: string; query: Query; running?: boolean; href?: string } = $props();
	let full = $state(false);
	// Deploy steps and Actions jobs name the same two fields differently.
	const log = new Resource<{ log?: string; clipped?: boolean; jobLog?: string; jobLogClipped?: boolean; jobLogImages?: { ref: string; digest?: string }[] }>(() => withQuery(url, { ...query, full }), { poll: () => (running ? 2500 : 0) });
	const text = $derived(log.data?.jobLog ?? log.data?.log ?? '');
	const clipped = $derived(log.data?.clipped || log.data?.jobLogClipped);

	let box = $state<HTMLPreElement>();
	let follow = true;
	$effect(() => {
		void text;
		if (box && follow) box.scrollTop = box.scrollHeight;
	});
</script>

<Section title="Log of {title}" foot={clipped ? 'Showing the end of the log.' : undefined}>
	{#snippet actions()}{#if href?.startsWith('https://')}<Btn icon="external" {href}>GitHub</Btn>{/if}{#if log.data?.clipped && !full}<Btn onclick={() => (full = true)}>Show all</Btn>{/if}{/snippet}
	<State of={log}>
		{#snippet children()}
			{#each log.data?.jobLogImages ?? [] as i (i.ref + i.digest)}
				<KV label="Image"><span class="mono image">{i.ref}{i.digest && !i.ref.includes('@') ? '@' + i.digest.slice(0, 19) : ''}</span> <Btn plain icon="copy" label="Copy image name" done="Copied." onclick={() => navigator.clipboard.writeText(i.digest && !i.ref.includes('@') ? `${i.ref}@${i.digest}` : i.ref)} /></KV>
			{/each}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre class="log" bind:this={box} tabindex="0" role="region" aria-label="Log of {title}" onscroll={(ev) => (follow = ev.currentTarget.scrollHeight - ev.currentTarget.scrollTop - ev.currentTarget.clientHeight < 30)}>{text || (running ? 'Waiting for output…' : 'No output.')}</pre>
		{/snippet}
	</State>
</Section>

<style>
	.image {
		overflow-wrap: anywhere;
	}
	pre {
		max-height: 62dvh;
		margin: 6px var(--bleed) 0 0;
		overflow: auto;
	}
</style>
