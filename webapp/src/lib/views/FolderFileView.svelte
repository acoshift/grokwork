<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, bytes } from '#lib/format.ts';
	import { colorFile } from '#lib/highlight.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FolderChange } from '#lib/types.ts';
	import { Btn, Code, Markdown, Row, Section, State } from '#lib/ui/index.ts';
	import { fromBase64, saveAs } from '#lib/ui/files.ts';
	import { quick } from '#lib/ui/quicklook.svelte.ts';
	import { changedBy, NO_HISTORY } from './folder.ts';
	import FolderDiff from './FolderDiff.svelte';
	import RecordHead from './RecordHead.svelte';
	// One project file as it is now, with its earlier versions.
	interface Body {
		name: string;
		size: number;
		content: string;
		contentType: string;
		text?: string;
	}
	let { project, file, canWrite, pane, ongone }: { project: string; file: string; canWrite: boolean; pane?: boolean; ongone: () => unknown } = $props();
	const base = $derived(path('projects', project, 'folder'));
	const one = new Resource<Body>(() => withQuery(base + '/file', { path: file }), { live: ['history'] });
	const past = new Resource<{ changes: FolderChange[] }>(() => withQuery(base + '/history', { path: file }), { live: ['history'] });
	let shown = $state('');
	const bytesOf = (b: Body) => fromBase64(b.content, 'application/octet-stream');
	const save = (b: Body) => saveAs(bytesOf(b), b.name);
	const look = (b: Body) => quick.look([{ name: b.name, size: b.size, load: async () => bytesOf(b) }]);
	const gone = (c: FolderChange) => c.files.some((f) => f.path === file && f.status === 'deleted');
</script>

<div class="record">
	<div class="stack">
		<State of={one}>
			{#snippet children(b)}
				<RecordHead title={b.name} href={pane ? withQuery(base + '/file', { path: file }) : undefined}>
					{#snippet facts()}<span class="mono">{file}</span><span>{bytes(b.size)}</span>{/snippet}
					{#if b.text === undefined}<Btn primary icon="file" onclick={() => look(b)}>Open</Btn>{/if}
					<Btn icon="download" onclick={() => save(b)}>Download</Btn>
					{#if canWrite}
						<Btn
							icon="trash"
							danger
							confirm={{ title: `Delete “${file}”?`, message: `Sessions stop seeing it at once. ${b.size > NO_HISTORY ? 'It is too large for the history, so this can’t be undone.' : 'You can restore it from the history.'}`, ok: 'Delete', danger: true }}
							onclick={async () => {
								await post(base + '/delete', { path: file });
								await ongone();
							}}>Delete</Btn
						>
					{/if}
				</RecordHead>
				{#if b.text === undefined}<!-- It opens in the quick view. -->
				{:else if /\.(md|markdown)$/i.test(file)}<Section padded><Markdown text={b.text} {project} /></Section>
				{:else}{const colors = $derived(colorFile(file, b.text))}<Section><pre>{#if colors}{#each colors as line, i (i)}<Code tokens={line} />{'\n'}{/each}{:else}{b.text}{/if}</pre></Section>{/if}
			{/snippet}
		</State>
		<State of={past}>
			{#snippet children(d)}
				<Section title="History" foot={d.changes.length ? undefined : 'No change is recorded yet. A file over 20 MB has no history.'}>
					{#each d.changes as c, i (c.id)}
						<Row title={changedBy(c)} sub={ago(c.at)}>
							{#snippet end()}
								<Btn onclick={() => (shown = shown === c.id ? '' : c.id)}>{shown === c.id ? 'Hide' : 'Changes'}</Btn>
								{#if canWrite && i > 0 && !gone(c)}
									<Btn
										done="Restored."
										confirm={{ title: 'Restore this version?', message: 'It replaces the file for every session. Today’s version stays in the history.', ok: 'Restore' }}
										onclick={async () => {
											await post(base + '/restore', { path: file, id: c.id });
											await Promise.all([one.reload(), past.reload()]);
										}}>Restore</Btn
									>
								{/if}
							{/snippet}
						</Row>
						{#if shown === c.id}<FolderDiff {project} id={c.id} {file} />{/if}
					{/each}
				</Section>
			{/snippet}
		</State>
	</div>
</div>

<style>
	pre {
		margin: 0;
		padding: 12px 16px;
		overflow-x: auto;
		font: 12px/1.6 var(--mono);
	}
</style>
