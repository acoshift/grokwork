<script lang="ts">
	import { get, path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, bytes } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { leave, open, param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FileList, StorageFile } from '#lib/types.ts';
	import { Btn, Empty, Page, Row, Section, State } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { base64, fromBase64, pickFiles } from '#lib/ui/files.ts';
	import { quick } from '#lib/ui/quicklook.svelte.ts';
	import FilesTabs from './FilesTabs.svelte';
	import FileUpload from './FileUpload.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'files'));
	// Links from before this app call it path.
	const prefix = $derived(param('prefix') || param('path'));
	const list = new Resource<FileList>(() => withQuery(base, { prefix }));
	const canWrite = $derived(me.canStore(project));
	const parent = $derived.by(() => {
		const up = prefix.replace(/\/$/, '').split('/').slice(0, -1).join('/');
		return up && prefix.endsWith('/') ? up + '/' : up;
	});

	let busy = $state('');

	const shows = (f: StorageFile) => !f.isDir && !!f.key && !f.cannotDownload && f.downloadable !== false;
	function pick(f: StorageFile) {
		if (f.isDir) return void open(base, { prefix: f.path || f.key });
		if (!shows(f)) {
			if (f.openURL?.startsWith('https://')) leave(f.openURL);
			return;
		}
		const files = list.data!.files.filter(shows);
		const from = base;
		void quick.look(
			files.map((f) => ({
				name: f.name || f.key!,
				size: f.size || undefined,
				load: async (signal) => {
					const b = await get<{ name?: string; content: string; contentType?: string }>(withQuery(from + '/download', { key: f.key }), signal);
					const type = b.contentType ?? 'application/octet-stream';
					// A Google document comes as a PDF, and its name says so.
					return new File([fromBase64(b.content, type)], b.name || f.name || 'file', { type });
				}
			})),
			files.indexOf(f)
		);
	}
	async function upload(picked: File[]) {
		for (const f of pickFiles([], picked)) {
			const folder = prefix && !prefix.endsWith('/') ? prefix + '/' : prefix;
			let overwrite = false;
			if (list.data?.files.some((x) => !x.isDir && x.name === f.name)) {
				if (!(await dialogs.confirm({ title: `Replace “${f.name}”?`, message: 'A file with this name is already here.', ok: 'Replace', danger: true }))) continue;
				overwrite = true;
			}
			busy = 'upload';
			const ok = await act(async () => post(base + '/upload', { key: folder + f.name, content: await base64(f), encoding: 'base64', overwrite }), `Uploaded ${f.name}.`);
			busy = '';
			if (!ok) break;
		}
		await list.reload();
	}
	const source = (d: FileList) =>
		[
			d.storageBackend === 'gdrive' ? 'Google Drive' : d.storageBucket ? `gs://${[d.storageBucket, d.storagePrefix].filter(Boolean).join('/')}` : '',
			d.storageInherited ? 'the global storage' : ''
		]
			.filter(Boolean)
			.join(', ');
	const off = (d: FileList) => (d.storageDisabled ? 'Files are turned off for this project.' : d.storageNotConfigured || d.configured === false ? 'No storage is connected to this project yet.' : '');
</script>

{#snippet tabs()}<FilesTabs {project} now="files" />{/snippet}
<Page
	title={prefix ? prefix.replace(/\/$/, '').split('/').pop()! : 'Files'}
	subtitle={[project, parent.replace(/\/$/, '')].filter(Boolean).join(', ')}
	back={prefix ? withQuery(base, { prefix: parent }) : device.phone ? path('projects', project) : undefined}
	controls={prefix ? undefined : tabs}
>
	{#snippet actions()}
		{#if list.data?.folderOpenURL?.startsWith('https://')}<Btn icon="external" label="Open in Google Drive" href={list.data.folderOpenURL} />{/if}
		{#if canWrite && list.data && !off(list.data)}<FileUpload busy={busy === 'upload'} onfiles={(f) => void upload(f)} />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{#if off(data)}<Empty icon="folder" title={off(data)}>{#if me.isAdmin}<Btn href={withQuery(path('projects', project, 'settings'), { pane: 'storage' })}>Storage settings</Btn>{/if}</Empty>
			{:else}
				<Section foot={[data.clipped ? `Showing ${data.files.length} of ${data.total}.` : '', source(data)].filter(Boolean).join(' ') || undefined}>
					{#each data.files as f (f.key || f.path || f.name)}
						{const drive = $derived(f.openURL?.startsWith('https://'))}
						{const gone = $derived(canWrite && f.key && !f.isDir)}
						{#snippet end()}
							{#if drive}<Btn plain icon="external" label="Open {f.name} in Drive" onclick={() => leave(f.openURL!)} />{/if}
							{#if gone}
								<Btn
									plain
									icon="trash"
									label="Delete {f.name}"
									confirm={{ title: `Delete “${f.name}”?`, message: 'It is removed from storage. This can’t be undone here.', ok: 'Delete', danger: true }}
									onclick={async () => {
										await post(base + '/delete', { key: f.key });
										await list.reload();
									}}
								/>
							{/if}
						{/snippet}
						<Row icon={f.isDir ? 'folder' : 'file'} title={f.name || f.key} sub={f.isDir ? 'Folder' : [f.kindLabel, f.size ? bytes(f.size) : '', ago(f.updated, true)].filter(Boolean).join(', ')} onclick={() => pick(f)} end={drive || gone ? end : undefined} />
					{:else}<Empty icon="folder" title="No files" text={canWrite ? 'Upload some, and the whole team has them.' : undefined} />{/each}
				</Section>
			{/if}
		{/snippet}
	</State>
</Page>
