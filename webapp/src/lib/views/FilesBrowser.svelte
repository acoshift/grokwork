<script lang="ts">
	import { get, path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, bytes } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { leave, open, param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FileList, StorageFile } from '#lib/types.ts';
	import { Btn, Empty, Icon, Page, Section, State } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { base64, fromBase64, pickFiles } from '#lib/ui/files.ts';
	import { quick } from '#lib/ui/quicklook.svelte.ts';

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

<Page title="Files" subtitle={project} back={device.phone ? path('projects', project) : undefined}>
	{#snippet actions()}
		{#if list.data?.folderOpenURL?.startsWith('https://')}<Btn icon="external" href={list.data.folderOpenURL}>Drive</Btn>{/if}
		{#if canWrite && list.data && !off(list.data)}
			<label class="upload">
				{busy === 'upload' ? 'Uploading…' : 'Upload'}
				<input type="file" multiple class="sr" disabled={busy === 'upload'} onchange={(ev) => (void upload([...(ev.currentTarget.files ?? [])]), (ev.currentTarget.value = ''))} />
			</label>
		{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{#if off(data)}<Empty icon="folder" title={off(data)}>{#if me.isAdmin}<Btn href={withQuery(path('projects', project, 'settings'), { pane: 'storage' })}>Storage settings</Btn>{/if}</Empty>
			{:else}
				<Section title={prefix || undefined} foot={[data.clipped ? `Showing ${data.files.length} of ${data.total}.` : '', source(data)].filter(Boolean).join(' ') || undefined}>
					{#if prefix}
						<button type="button" class="f row" onclick={() => open(base, { prefix: parent })}><Icon name="back" size={18} />Back</button>
					{/if}
					{#each data.files as f (f.key || f.path || f.name)}
						<div class="line row">
							<button type="button" class="f" onclick={() => pick(f)}>
								<Icon name={f.isDir ? 'folder' : 'clip'} size={18} weight={1.6} />
								<span class="grow name">{f.name || f.key}</span>
								<span class="sec small">{f.isDir ? '' : [f.kindLabel, f.size ? bytes(f.size) : '', ago(f.updated, true)].filter(Boolean).join(', ')}</span>
							</button>
							{#if f.openURL?.startsWith('https://')}<Btn plain icon="external" label="Open {f.name} in Drive" onclick={() => leave(f.openURL!)} />{/if}
							{#if canWrite && f.key && !f.isDir}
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
						</div>
					{:else}<Empty icon="folder" title="No files" />{/each}
				</Section>
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.line,
	.f {
		display: flex;
		align-items: center;
	}
	.line {
		padding-right: 10px;
	}
	.row + .row {
		border-top: 0.5px solid var(--line);
	}
	.f {
		flex: 1;
		min-width: 0;
		width: 100%;
		gap: 10px;
		min-height: 46px;
		padding: 8px 16px;
		border: 0;
		background: none;
		text-align: left;
	}
	.name {
		overflow-wrap: anywhere;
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
	@media (hover: hover) {
		.f:hover {
			background: var(--fill);
		}
	}
	:global([data-ui='mac']) .f {
		min-height: 32px;
		padding: 4px 6px;
	}
	:global([data-ui='mac']) .upload {
		min-height: 28px;
		padding: 0 12px;
		border-radius: 8px;
		font-size: 13px;
	}
</style>
