<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, bytes, plural } from '#lib/format.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { FolderChange, FolderFile } from '#lib/types.ts';
	import { Btn, Empty, Field, FormSheet, Page, Pop, Row, Section, State } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { base64, pickFiles } from '#lib/ui/files.ts';
	import FilesTabs from './FilesTabs.svelte';
	import FileUpload from './FileUpload.svelte';
	import FolderChangeView from './FolderChangeView.svelte';
	import FolderFileView from './FolderFileView.svelte';
	import { changedBy } from './folder.ts';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'folder'));
	const past = $derived(param('show') === 'history');
	const files = new Resource<{ files: FolderFile[]; truncated?: boolean; canWrite?: boolean }>(() => base, { live: ['history'] });
	const history = new Resource<{ changes: FolderChange[] }>(() => base + '/history', { live: ['history'] });
	const dir = $derived(param('path'));
	const order = $derived(param('order'));
	const sel = $derived(param('sel'));

	/** What is directly in the open folder: its folders with how many files each has, and its files. */
	const inside = $derived.by(() => {
		const all = files.data?.files ?? [];
		const under = dir ? dir + '/' : '';
		const folders = new Map<string, number>();
		const here: FolderFile[] = [];
		for (const f of all) {
			if (!f.path.startsWith(under)) continue;
			const rest = f.path.slice(under.length);
			const cut = rest.indexOf('/');
			if (cut < 0) here.push(f);
			else folders.set(rest.slice(0, cut), (folders.get(rest.slice(0, cut)) ?? 0) + 1);
		}
		if (order === 'new') here.sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
		if (order === 'big') here.sort((a, b) => b.size - a.size);
		return { folders: [...folders].sort(([a], [b]) => a.localeCompare(b)), files: here };
	});
	const leaf = (p: string) => p.split('/').pop()!;
	const fileHref = (f: FolderFile) => withQuery(base + '/file', { path: f.path });
	const changeHref = (c: FolderChange) => withQuery(base + '/change', { id: c.id });
	const VERB = { added: 'added', changed: 'replaced', deleted: 'deleted' };
	const what = (c: FolderChange) => (c.files.length === 1 ? `${leaf(c.files[0].path)} ${VERB[c.files[0].status]}` : `${plural(c.files.length, 'file')} changed`);
	const pick = (key: string) => () => void setParam('sel', key);

	let folder = $state('');
	let picked = $state.raw<File[]>([]);
	let asking = $state(false);
	function choose(list: File[]) {
		folder = dir;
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
		await Promise.all([files.reload(), history.reload()]);
	}
	const gone = async () => {
		await setParam('sel', undefined);
		await files.reload();
	};
</script>

{#snippet change(c: FolderChange)}
	<Row title={what(c)} sub={[changedBy(c), ago(c.at, true)].join(', ')} selected={sel === 'c:' + c.id} href={device.phone ? changeHref(c) : undefined} onclick={device.phone ? undefined : pick('c:' + c.id)} />
{/snippet}
{#snippet controls()}
	<FilesTabs {project} now="folder" />
	{#if inside.files.length > 1}<Pop label="Order" value={order} options={[{ value: '', label: 'By name' }, { value: 'new', label: 'Newest first' }, { value: 'big', label: 'Largest first' }]} onpick={(v) => setParam('order', v)} />{/if}
{/snippet}

<Page
	title={past ? 'Changes' : dir ? leaf(dir) : 'Files'}
	subtitle={past ? `Of the files in ${project}` : [project, dir.split('/').slice(0, -1).join('/')].filter(Boolean).join(', ')}
	back={past ? base : dir ? withQuery(base, { path: dir.split('/').slice(0, -1).join('/'), order }) : device.phone ? path('projects', project) : undefined}
	controls={past ? undefined : controls}
	sideOpen={!!sel}
>
	{#snippet actions()}{#if files.data?.canWrite && !past}<FileUpload onfiles={choose} />{/if}{/snippet}
	{#snippet side()}
		{#if sel}
			{#key sel}
				{#if sel.startsWith('c:')}<FolderChangeView {project} id={sel.slice(2)} canWrite={!!files.data?.canWrite} pane />
				{:else}<FolderFileView {project} file={sel} canWrite={!!files.data?.canWrite} pane ongone={gone} />{/if}
			{/key}
		{:else}<Empty title="Nothing selected" />{/if}
	{/snippet}
	{#if past}
		<State of={history}>
			{#snippet children(h)}
				<Section>{#each h.changes as c (c.id)}{@render change(c)}{:else}<Empty title="No changes yet" text="They show here once a session or a person makes one." />{/each}</Section>
			{/snippet}
		</State>
	{:else}
		<State of={files}>
			{#snippet children(d)}
				{#if d.truncated}<p class="sec">Showing the first {d.files.length} files.</p>{/if}
				{#if inside.folders.length || inside.files.length}
					<Section>
						{#each inside.folders as [name, n] (name)}<Row icon="folder" title={name} sub={plural(n, 'file')} href={withQuery(base, { path: dir ? `${dir}/${name}` : name, order })} />{/each}
						{#each inside.files as f (f.path)}<Row icon="file" title={leaf(f.path)} sub={[bytes(f.size), ago(f.at, true)].join(', ')} selected={sel === f.path} href={device.phone ? fileHref(f) : undefined} onclick={device.phone ? undefined : pick(f.path)} />{/each}
					</Section>
				{:else if dir}<Empty title="This folder is empty" />
				{:else}<Empty title="No files yet" text="Files here are in none of the repositories, such as a design spec. Every session of this project can read them, and sessions that ship can change them." />{/if}
				{#if !dir && history.data?.changes.length}
					<Section title="Last changes">
						{#snippet actions()}{#if history.data!.changes.length > 5}<Btn href={withQuery(base, { show: 'history' })}>Show all</Btn>{/if}{/snippet}
						{#each history.data.changes.slice(0, 5) as c (c.id)}{@render change(c)}{/each}
					</Section>
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>

<FormSheet title={picked.length === 1 ? `Upload ${picked[0].name}` : `Upload ${plural(picked.length, 'file')}`} ok="Upload" bind:open={asking} submit={upload}>
	<Field label="Folder" bind:value={folder} mono autofocus placeholder="design-spec" help="Empty is the top of the project folder. Each file can be up to 20 MB." />
</FormSheet>
