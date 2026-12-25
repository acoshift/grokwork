<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, bytes, plural } from '#lib/format.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FolderChange, FolderFile } from '#lib/types.ts';
	import { Field, FormSheet, Segmented, type Col } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { base64, pickFiles } from '#lib/ui/files.ts';
	import FolderChangeView from './FolderChangeView.svelte';
	import FolderFileView from './FolderFileView.svelte';
	import { changedBy } from './folder.ts';
	import RecordBoard from './RecordBoard.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'folder'));
	const past = $derived(param('show') === 'history');
	const files = new Resource<{ files: FolderFile[]; truncated?: boolean; canWrite?: boolean }>(() => base, { live: ['history'] });
	const history = new Resource<{ changes: FolderChange[] }>(() => (past ? base + '/history' : null), { live: ['history'] });
	const fileCols: Col<FolderFile>[] = [
		{ label: 'File', width: 64, mono: true, text: (f) => f.path },
		{ label: 'Size', width: 16, text: (f) => bytes(f.size), sort: (f) => f.size },
		{ label: 'Changed', width: 20, text: (f) => ago(f.at, true), sort: (f) => -Date.parse(f.at) }
	];
	const changeCols: Col<FolderChange>[] = [
		{ label: 'Files', width: 54, text: (c) => (c.files.length === 1 ? c.files[0].path : plural(c.files.length, 'file')) },
		{ label: 'Changed by', width: 26, text: changedBy },
		{ label: 'When', width: 20, text: (c) => ago(c.at, true), sort: (c) => -Date.parse(c.at) }
	];
	async function show(v: string) {
		await setParam('sel', undefined);
		await setParam('show', v);
	}

	let folder = $state('');
	let picked = $state.raw<File[]>([]);
	let asking = $state(false);
	function choose(list: File[]) {
		picked = pickFiles([], list);
		asking = picked.length > 0;
	}
	async function upload() {
		const into = folder.trim().replace(/^\/+|\/+$/g, '');
		for (const f of picked) {
			const to = into ? `${into}/${f.name}` : f.name;
			const send = async (overwrite: boolean) => post(base + '/upload', { path: to, content: await base64(f), overwrite });
			const old = files.data?.files.find((x) => x.path === to);
			if (old) {
				if (!(await dialogs.confirm({ title: `Replace “${to}”?`, message: `Sessions see the new file at once. ${old.noHistory ? 'The old one is too large for the history, so it is lost.' : 'The old version stays in the history.'}`, ok: 'Replace', danger: true }))) continue;
				await send(true);
			} else await send(false);
		}
		await files.reload();
	}
	const gone = async () => {
		await setParam('sel', undefined);
		await files.reload();
	};
</script>

{#snippet controls()}
	<Segmented label="Show" options={[{ value: '', label: 'Files' }, { value: 'history', label: 'History' }]} value={past ? 'history' : ''} onpick={show} />
{/snippet}
{#snippet actions()}
	{#if files.data?.canWrite}
		<label class="upload">
			Upload
			<input type="file" multiple class="sr" onchange={(ev) => (choose([...(ev.currentTarget.files ?? [])]), (ev.currentTarget.value = ''))} />
		</label>
	{/if}
{/snippet}

{#if past}
	<RecordBoard title="Project files" one="change" icon="history" {project} of={history} rows={(d) => d.changes} cols={changeCols} key={(c) => c.id} href={(c) => withQuery(base + '/change', { id: c.id })} {controls} {actions} empty="Changes show here once a session or a person makes one.">
		{#snippet detail(k)}<FolderChangeView {project} id={k} canWrite={!!files.data?.canWrite} />{/snippet}
	</RecordBoard>
{:else}
	<RecordBoard title="Project files" one="file" icon="clip" {project} of={files} rows={(d) => d.files} cols={fileCols} key={(f) => f.path} href={(f) => withQuery(base + '/file', { path: f.path })} {controls} {actions} empty="Files here are in none of the repositories, such as a design spec. Every session of this project can read them, and sessions that ship can change them.">
		{#snippet above(d)}{#if d.truncated}<p class="note">Showing the first {d.files.length} files.</p>{/if}{/snippet}
		{#snippet detail(k)}<FolderFileView {project} file={k} canWrite={!!files.data?.canWrite} pane ongone={gone} />{/snippet}
	</RecordBoard>
{/if}

<FormSheet title={picked.length === 1 ? `Upload ${picked[0].name}` : `Upload ${plural(picked.length, 'file')}`} ok="Upload" bind:open={asking} submit={upload}>
	<Field label="Folder" bind:value={folder} mono autofocus placeholder="design-spec" help="Empty is the top of the project folder. Each file can be up to 20 MB." />
</FormSheet>

<style>
	.note {
		padding: 12px 16px;
		color: var(--sec);
	}
	.upload {
		position: relative;
		display: inline-flex;
		align-items: center;
		min-height: 36px;
		padding: 0 16px;
		border-radius: 99px;
		background: var(--ink);
		color: var(--onink);
		font-size: 15px;
		font-weight: 600;
		cursor: pointer;
	}
	.upload:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
		outline-offset: 1px;
	}
	:global([data-ui='mac']) .upload {
		min-height: 28px;
		padding: 0 12px;
		border-radius: 8px;
		font-size: 13px;
	}
</style>
