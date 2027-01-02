<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact, plural } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FolderChange } from '#lib/types.ts';
	import { Btn, Empty, Page, State } from '#lib/ui/index.ts';
	import { changedBy } from './folder.ts';
	import FolderDiff from './FolderDiff.svelte';
	import RecordHead from './RecordHead.svelte';
	// One recorded change of the project files, file by file.
	let { project, id, canWrite, pane }: { project: string; id: string; canWrite: boolean; pane?: boolean } = $props();
	const base = $derived(path('projects', project, 'folder'));
	const all = new Resource<{ changes: FolderChange[] }>(() => base + '/history', { live: ['history'] });
	const SHOWN = 20;
	const one = $derived(all.data?.changes.find((x) => x.id === id));
	const title = $derived(one ? (one.files.length === 1 ? one.files[0].path.split('/').pop()! : `${plural(one.files.length, 'file')} changed`) : 'Change');
</script>

{#snippet body()}
	<State of={all}>
		{#snippet children(d)}
			{const c = $derived(d.changes.find((x) => x.id === id))}
			{#if c}
				<div class="record">
					<div class="stack">
						<RecordHead {title} href={pane ? withQuery(base + '/change', { id }) : undefined}>
							{#snippet facts()}<span>{changedBy(c)}</span><span title={exact(c.at)}>{ago(c.at, true)}</span>{/snippet}
							{#if pane && c.sessionId}<Btn href={to(sessionPath(c.sessionId))}>Open session</Btn>{/if}
						</RecordHead>
						{#each c.files.slice(0, SHOWN) as f (f.path)}
							<div class="file">
								<h3><span class="mono">{f.path}</span> <span class="sec">{f.status}</span></h3>
								{#if canWrite && f.status !== 'added'}
									<Btn
										done="Restored."
										confirm={{ title: `Restore “${f.path}”?`, message: 'The version from before this change replaces the file for every session. Today’s version stays in the history.', ok: 'Restore' }}
										onclick={async () => {
											await post(base + '/restore', { path: f.path, id: c.id, before: true });
											await all.reload();
										}}>Undo</Btn
									>
								{/if}
								<div class="diff"><FolderDiff {project} id={c.id} file={f.path} /></div>
							</div>
						{/each}
						{#if c.files.length > SHOWN}<p class="sec">And {c.files.length - SHOWN} more.</p>{/if}
					</div>
				</div>
			{:else}<Empty icon="history" title="This change is not in the latest history" />{/if}
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet main()}<Btn primary href={to(sessionPath(one!.sessionId!))}>Open session</Btn>{/snippet}
	<Page {title} subtitle={project} inline late back={withQuery(base, { show: 'history' })} main={one?.sessionId ? main : undefined}>{@render body()}</Page>
{/if}

<style>
	.file {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 12px;
	}
	h3 {
		flex: 1;
		min-width: 0;
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	h3 .sec {
		font-weight: 400;
	}
	.diff {
		flex: 1 1 100%;
		min-width: 0;
	}
</style>
