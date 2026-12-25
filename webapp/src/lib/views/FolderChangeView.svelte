<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FolderChange } from '#lib/types.ts';
	import { Btn, Empty, State } from '#lib/ui/index.ts';
	import { changedBy } from './folder.ts';
	import FolderDiff from './FolderDiff.svelte';
	import RecordHead from './RecordHead.svelte';
	// One recorded change of the project files, file by file.
	let { project, id, canWrite }: { project: string; id: string; canWrite: boolean } = $props();
	const base = $derived(path('projects', project, 'folder'));
	const all = new Resource<{ changes: FolderChange[] }>(() => base + '/history', { live: ['history'] });
	const SHOWN = 20;
</script>

<State of={all}>
	{#snippet children(d)}
		{const c = $derived(d.changes.find((x) => x.id === id))}
		{#if c}
			<div class="record">
				<div class="stack">
					<RecordHead title={plural(c.files.length, 'file')}>
						{#snippet facts()}<span>{changedBy(c)}, {ago(c.at)}</span>{/snippet}
						{#if c.sessionId}<Btn href={to(sessionPath(c.sessionId))}>Open the session</Btn>{/if}
					</RecordHead>
					{#each c.files.slice(0, SHOWN) as f (f.path)}
						<div class="file">
							<span class="mono name">{f.path}</span>
							<span class="sec small">{f.status}</span>
							{#if canWrite && f.status !== 'added'}
								<Btn
									done="Restored."
									confirm={{ title: `Restore “${f.path}”?`, message: 'The version from before this change replaces the file for every session. Today’s version stays in the history.', ok: 'Restore' }}
									onclick={async () => {
										await post(base + '/restore', { path: f.path, id: c.id, before: true });
										await all.reload();
									}}>Restore the version before</Btn
								>
							{/if}
						</div>
						<FolderDiff {project} id={c.id} file={f.path} />
					{/each}
					{#if c.files.length > SHOWN}<p class="sec">And {c.files.length - SHOWN} more.</p>{/if}
				</div>
			</div>
		{:else}<Empty icon="history" title="This change is not in the latest history" />{/if}
	{/snippet}
</State>

<style>
	.file {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.name {
		flex: 1 1 100%;
		overflow-wrap: anywhere;
	}
</style>
