<script lang="ts">
	import { path, withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CodeEntry, CodeList } from '#lib/types.ts';
	import { Icon, State } from '#lib/ui/index.ts';
	import CodeTree from './CodeTree.svelte';
	// One folder of the repository beside the open file, with the folders on the way to the
	// open one unfolded in it.
	interface Props {
		project: string;
		at: Query;
		/** The folder that this draws. */
		of?: string;
		/** The folder that is open. */
		dir: string;
		file: string;
		link: (over: Record<string, string>) => string;
	}
	let { project, at, of = '', dir, file, link }: Props = $props();
	const list = new Resource<CodeList>(() => withQuery(path('projects', project, 'code'), { ...at, path: of }));
	const depth = $derived(of ? of.split('/').length : 0);
	const entries = $derived<CodeEntry[]>(list.data?.entries ?? list.data?.files ?? []);
	const unfolded = (p: string) => dir === p || dir.startsWith(p + '/');
	const up = (p: string) => p.split('/').slice(0, -1).join('/');
</script>

<State of={list}>
	{#snippet children(data)}
		<ul>
			{#each entries as e (e.path)}
				{const p = $derived(e.path ?? '')}
				<li>
					{#if e.kind === 'dir'}
						<a href={link({ path: unfolded(p) ? up(p) : p })} style:--in={depth} aria-expanded={unfolded(p)}><Icon name="folder" size={17} weight={1.6} /><span>{e.name}</span></a>
						{#if unfolded(p)}<CodeTree {project} {at} of={p} {dir} {file} {link} />{/if}
					{:else}<a href={link({ file: p })} style:--in={depth} class={{ on: p === file }} aria-current={p === file ? 'true' : undefined}><Icon name="file" size={17} weight={1.6} /><span>{e.name}</span></a>{/if}
				</li>
			{:else}<li class="sec small none" style:--in={depth}>Empty folder</li>{/each}
			{#if data.clipped}<li class="sec small none" style:--in={depth}>Showing {entries.length} of {data.total}</li>{/if}
		</ul>
	{/snippet}
</State>

<style>
	ul {
		padding: 0;
		list-style: none;
	}
	a,
	.none {
		padding: 6px 12px 6px calc(12px + 18px * var(--in));
	}
	a {
		display: flex;
		align-items: center;
		gap: 9px;
		min-height: 44px;
		border-radius: 14px;
		line-height: 20px;
		overflow-wrap: anywhere;
		text-decoration: none;
	}
	a span {
		min-width: 0;
	}
	.on {
		background: var(--fill);
		font-weight: 600;
	}
	:global([data-ui='mac']) a {
		min-height: 32px;
	}
	@media (hover: hover) {
		a:not(.on):hover {
			background: color-mix(in srgb, var(--fill) 60%, transparent);
		}
	}
</style>
