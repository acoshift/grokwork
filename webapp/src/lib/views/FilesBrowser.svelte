<script lang="ts">
	import { get, path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, bytes } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FileList, StorageFile } from '#lib/types.ts';
	import { Btn, Empty, Icon, Page, Section, Sheet, State } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { base64, fromBase64, pickFiles, saveAs } from '#lib/ui/files.ts';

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

	interface Body {
		name?: string;
		content: string;
		contentType?: string;
		previewKind?: string;
	}
	let shown = $state.raw<{ name: string; url: string; kind: string; file: StorageFile }>();
	let previewing = $state(false);
	$effect(() => {
		const url = shown?.url;
		return () => url && URL.revokeObjectURL(url);
	});
	let busy = $state('');

	async function download(f: StorageFile) {
		const b = await get<Body>(withQuery(base + '/download', { key: f.key }));
		await saveAs(fromBase64(b.content, b.contentType ?? 'application/octet-stream'), b.name || f.name || 'file');
	}
	async function pick(f: StorageFile) {
		if (f.isDir) return void open(base, { prefix: f.path || f.key });
		if (!f.key || f.cannotDownload || f.downloadable === false) {
			if (f.openURL?.startsWith('https://')) window.open(f.openURL, '_blank', 'noopener');
			return;
		}
		busy = f.key;
		await act(async () => {
			let b: Body | undefined;
			try {
				b = await get<Body>(withQuery(base + '/preview', { key: f.key }));
			} catch {
				// Not something a browser can show.
			}
			if (!b?.previewKind) return download(f);
			// The type comes from what the server recognised, never from the file’s
			// own claim, so nothing here can be opened as a page.
			const type = b.previewKind === 'pdf' ? 'application/pdf' : /^image\/(png|jpeg|gif|webp|avif)$/.test(b.contentType ?? '') ? b.contentType! : '';
			if (!type) return download(f);
			shown = { name: f.name ?? '', url: URL.createObjectURL(fromBase64(b.content, type)), kind: b.previewKind, file: f };
			previewing = true;
		});
		busy = '';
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
							<button type="button" class="f" aria-busy={busy === f.key} onclick={() => pick(f)}>
								<Icon name={f.isDir ? 'folder' : 'clip'} size={18} weight={1.6} />
								<span class="grow name">{f.name || f.key}</span>
								<span class="sec small">{f.isDir ? '' : [f.kindLabel, f.size ? bytes(f.size) : '', ago(f.updated, true)].filter(Boolean).join(', ')}</span>
							</button>
							{#if f.openURL?.startsWith('https://')}<Btn plain icon="external" label="Open {f.name} in Drive" onclick={() => void window.open(f.openURL, '_blank', 'noopener')} />{/if}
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

<Sheet title={shown?.name ?? ''} bind:open={previewing}>
	{#if shown?.kind === 'pdf'}<iframe src={shown.url} title={shown.name}></iframe>{:else if shown}<img src={shown.url} alt={shown.name} />{/if}
	{#snippet footer()}<Btn icon="download" onclick={() => download(shown!.file)}>Download</Btn>{/snippet}
</Sheet>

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
	.f[aria-busy='true'] {
		opacity: 0.5;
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
	iframe {
		width: 100%;
		height: 65dvh;
		border: 0;
		border-radius: 8px;
	}
	img {
		max-width: 100%;
		max-height: 65dvh;
		object-fit: contain;
		border-radius: 8px;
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
