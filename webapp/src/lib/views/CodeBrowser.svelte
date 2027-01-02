<script lang="ts">
	import { get, path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { bytes, plural, sha7 } from '#lib/format.ts';
	import { colorFile } from '#lib/highlight.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CodeEntry, CodeList, CodeRead, ProjectOverview } from '#lib/types.ts';
	import { fromBase64, saveAs } from '#lib/ui/files.ts';
	import { quick } from '#lib/ui/quicklook.svelte.ts';
	import { Act, Btn, Code, Empty, Field, FormSheet, Markdown, Menu, Page, Pop, Row, Search, Section, State } from '#lib/ui/index.ts';
	import { repoParam, repoSlug } from './repo';
	import CodeTree from './CodeTree.svelte';
	import RefPick from './RefPick.svelte';
	import RepoPick from './RepoPick.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'code'));
	const where = $derived(repoParam());
	const slug = $derived(repoSlug(where.owner, where.repo));
	const at = $derived({ ref: param('ref'), commit: param('commit'), ...where });
	const dir = $derived(param('path'));
	const q = $derived(param('q'));
	const file = $derived(param('file'));
	const list = new Resource<CodeList>(() => withQuery(base, { ...at, path: dir, q }));
	const read = new Resource<CodeRead>(() => (file ? withQuery(base + '/file', { ...at, path: file }) : null));
	const overview = new Resource<ProjectOverview>(() => path('projects', project));

	const link = (over: Record<string, string>) => to(base, { ref: param('ref'), commit: param('commit'), repo: slug, path: dir, q, file, ...over });
	const ref = $derived(param('ref') || list.data?.ref || '');
	const leaf = $derived(file.split('/').pop() ?? '');
	const onFile = $derived(device.phone && !!file);
	const up = (p: string) => p.split('/').slice(0, -1).join('/');
	const commits = $derived([{ value: '', label: 'Latest' }, ...(list.data?.commits ?? []).map((c) => ({ value: c.sha, label: `${c.short || sha7(c.sha)} ${c.subject ?? ''}` }))]);
	let choosing = $state(false);
	let older = $state('');
	/** Makes the tree read its folders again after a fetch. */
	let fetched = $state(0);

	const entries = $derived((q ? list.data?.matches?.map((m): CodeEntry => ({ name: m.path || m.name, path: m.path || m.name })) : (list.data?.entries ?? list.data?.files)) ?? []);

	const readmePath = $derived(q || file ? undefined : entries.find((e) => e.kind !== 'dir' && /^readme(\.(md|markdown))?$/i.test(e.name ?? ''))?.path);
	const readme = new Resource<CodeRead>(() => (readmePath ? withQuery(base + '/file', { ...at, path: readmePath }) : null));
	/** Links in a README are relative to its folder, and lead to files here. */
	const linked = (text: string) =>
		text.replace(/(^|[^!])(\[[^\]\n]*\])\((?![a-z][a-z0-9+.-]*:|[/#])([^)\s#]+)(#[^)\s]*)?\)/gim, (all, before, label, to) => {
			try {
				const p = decodeURIComponent(new URL(to, `http://x/${dir ? dir + '/' : ''}`).pathname.slice(1)).replace(/\/$/, '');
				return `${before}${label}(${link({ file: p, path: up(p) })})`;
			} catch {
				return all;
			}
		});

	const refs = $derived([...(list.data?.branches ?? []), ...(list.data?.tags ?? []).map((t) => ({ value: t.ref, label: t.label || t.ref }))]);
	const lines = $derived.by(() => {
		const { tokens, content } = read.data ?? {};
		const text = content?.replace(/\n$/, '');
		return tokens ?? (text ? colorFile(read.data!.path ?? file, text) : undefined) ?? text?.split('\n').map((t) => [['', t]]) ?? [];
	});

	// An old link names a file in ?path=.
	$effect(() => {
		if (dir && !file && /^not a directory$/i.test(list.error)) void goto(link({ file: dir, path: dir.split('/').slice(0, -1).join('/') }) + location.hash, { replace: true });
	});
	// A line in the address, as #L12 or #L12-L20.
	const marked = $derived.by(() => {
		const m = /^#L(\d+)(?:-L?(\d+))?$/.exec(page.url.hash);
		return m ? [+m[1], +(m[2] ?? m[1])] : [0, 0];
	});
	let jumped = '';
	$effect(() => {
		const spot = file + page.url.hash;
		if (!marked[0] || !lines.length || jumped === spot) return;
		jumped = spot;
		void tick().then(() => document.getElementById('L' + marked[0])?.scrollIntoView({ block: 'center' }));
	});
	async function raw(signal?: AbortSignal) {
		const r = await get<{ content?: string; encoding?: string }>(withQuery(base + '/raw', { ...at, path: file }), signal);
		return r.encoding === 'base64' ? fromBase64(r.content ?? '', 'application/octet-stream') : new Blob([r.content ?? '']);
	}
	const save = async () => saveAs(await raw(), file.split('/').pop()!);
	async function jump(key: string, v: string) {
		for (const k of ['file', 'path', ...(key === 'commit' ? [] : ['commit'])]) await setParam(k, undefined);
		await setParam(key, v);
	}
	function special(f: CodeRead): string {
		if (f.submodule) return `Submodule at ${sha7(f.blob)}. It is not opened here.`;
		if (f.symlink) return `Link to ${f.linkText || 'something that is not text'}`;
		if (f.missingObject) return 'This clone does not have the file’s contents. Fetch and try again.';
		if (f.empty) return 'Empty file';
		if (f.tooBig || f.tooMany) return 'This file is too large to show.';
		if (f.binary) return 'Binary file';
		return '';
	}
</script>

{#snippet branch()}{#if refs.length}<RefPick label="Branch or tag" options={refs} value={ref} onpick={(v) => jump('ref', v)} />{/if}{/snippet}
{#snippet find()}<Search label="Find a file" value={q} onsearch={(v) => setParam('q', v)} wide={!device.mac} />{/snippet}
{#snippet controls()}
	{#if device.mac}
		{@render find()}
		{@render branch()}
		{#if list.data?.commits?.length}<Pop label="Commit" value={param('commit')} options={commits} onpick={(v) => jump('commit', v)} />{/if}
	{/if}
	<RepoPick repos={overview.data?.githubRepos} />
{/snippet}

{#snippet notes(data: CodeList)}
	{#if data.queryNote}<p class="sec small">{data.queryNote}</p>
	{:else if q && data.queryClipped}<p class="sec small">Showing {data.queryShown} of {data.queryTotal}.</p>
	{:else if data.clipped}<p class="sec small">Showing {entries.length} of {data.total}.</p>{/if}
{/snippet}

{#snippet folder()}
	<State of={list}>
		{#snippet children(data)}
			<Section>
				{#each entries as e (e.path)}
					{const isDir = $derived(e.kind === 'dir')}
					<Row icon={isDir ? 'folder' : 'file'} title={e.name} trail={isDir || q ? undefined : e.meta || (e.size !== undefined && e.size >= 0 ? bytes(e.size) : undefined)} selected={!device.phone && e.path === file} href={isDir ? link({ path: e.path ?? '', q: '' }) : link({ file: e.path ?? '' })} />
				{:else}<Empty title={q ? 'No file matches' : 'Empty folder'} />{/each}
			</Section>
			{@render notes(data)}
		{/snippet}
	</State>
{/snippet}

{#snippet about()}
	{#if readme.data?.content && !special(readme.data)}<Section title="Read me"><div class="readme"><Markdown text={linked(readme.data.content)} {project} /></div></Section>{/if}
{/snippet}

{#snippet tools(f: CodeRead)}
	<Menu
		label="File actions"
		items={[
			...(f.commit ? [{ label: 'Open the commit', icon: 'history', href: to(path('projects', project, 'commits', f.commit), { repo: slug }) } as const] : []),
			...(!f.submodule && !f.symlink && !f.tooBig && !f.missingObject ? [{ label: 'Download', icon: 'download', onclick: save } as const] : []),
			{ label: 'Copy the path', icon: 'copy', done: 'Path copied.', onclick: () => navigator.clipboard.writeText(f.path ?? file) }
		]}
	/>
{/snippet}

{#snippet source()}
	<State of={read}>
		{#snippet children(f)}
			{const note = $derived(special(f))}
			<div class="file">
				<header>
					<h2 class={{ 'record-title': device.phone }}>{leaf}</h2>
					<span class="sec about">{[(f.path ?? file).split('/').slice(0, -1).join('/'), lines.length && !note ? plural(lines.length, 'line') : '', bytes(f.size)].filter(Boolean).join(', ')}</span>
					{#if lines.length > 1 && !note}<input inputmode="numeric" aria-label="Go to line" placeholder="Line" onchange={(ev) => +ev.currentTarget.value > 0 && (location.hash = 'L' + Math.min(+ev.currentTarget.value, lines.length))} />{/if}
					{#if !device.phone}{@render tools(f)}{/if}
				</header>
				{#if note}<p class="sec">{note}</p>{#if f.binary && !f.tooBig}<p><Btn onclick={() => quick.look([{ name: leaf, size: f.size, load: raw }])}>Open</Btn></p>{/if}
				{:else}
					{#if f.lfs}<p class="sec">A Git LFS pointer. The real contents are not in this view.</p>{/if}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<div class="code" tabindex="0" role="region" aria-label="Contents of {f.path}">
						<ol>{#each lines as line, i (i)}<li id="L{i + 1}" class={{ marked: i + 1 >= marked[0] && i < marked[1] }}><a class="ln" href="#L{i + 1}" aria-label="Line {i + 1}">{i + 1}</a><code><Code tokens={line} />{'\n'}</code></li>{/each}</ol>
					</div>
				{/if}
			</div>
		{/snippet}
	</State>
{/snippet}

{#snippet actions()}
	{#if onFile}{#if read.data}{@render tools(read.data)}{/if}
	{:else}
		{#if !device.mac}{@render branch()}{/if}
		<Act icon="history" label="Commits" href={to(path('projects', project, 'commits'), { ref: param('ref'), repo: slug })} />
		<Menu
			label="Code actions"
			items={[
				...(!device.mac && list.data?.commits?.length ? [{ label: 'Choose a commit…', icon: 'clock', onclick: () => ((older = param('commit')), (choosing = true)) } as const] : []),
				...(me.isMember
					? [
							{
								label: 'Fetch from remote',
								icon: 'download',
								done: 'Up to date with the remote.',
								onclick: async () => {
									await post(base + '/fetch', { ...at });
									await list.reload();
									fetched++;
								}
							} as const
						]
					: [])
			]}
		/>
	{/if}
{/snippet}

<Page
	title={onFile ? leaf : device.phone && dir ? dir.split('/').pop()! : 'Code'}
	subtitle={[project, param('commit') ? `at ${sha7(param('commit'))}` : ref === 'HEAD' ? '' : ref].filter(Boolean).join(', ')}
	back={device.phone ? (file ? link({ file: '' }) : dir || q ? link({ q: '', path: q ? dir : up(dir) }) : path('projects', project)) : undefined}
	inline={onFile}
	late={onFile}
	controls={!onFile && (device.mac || (overview.data?.githubRepos?.length ?? 0) > 1) ? controls : undefined}
	wide
	{actions}
>
	{#if device.phone}
		{#if file}{@render source()}{:else}<div>{@render find()}</div>{@render folder()}{#if !q}{@render about()}{/if}{/if}
	{:else}
		<div class="split">
			<div class="tree">
				{#if device.pad}<div>{@render find()}</div>{/if}
				{#if q}{@render folder()}{:else}<nav aria-label="Files">{#key JSON.stringify(at) + fetched}<CodeTree {project} {at} {dir} {file} {link} />{/key}</nav>{/if}
			</div>
			<div class="pane">{#if file}{@render source()}{:else if readme.data?.content}{@render about()}{:else}<Empty title="No file selected" text="Pick one on the left." />{/if}</div>
		</div>
	{/if}
</Page>

<FormSheet title="Choose a commit" ok="Show" note="Shows the code as it was then." bind:open={choosing} submit={() => jump('commit', older)}>
	<Field label="Commit" bind:value={older} options={commits} />
</FormSheet>

<style>
	nav {
		margin-left: -12px;
	}
	.split {
		display: flex;
		align-items: stretch;
		gap: 28px;
		min-height: calc(100dvh - 180px);
	}
	.tree {
		flex: 0 0 300px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding-right: 16px;
		border-right: 1px solid var(--line);
		/* Its lists end at the column, and not at the screen's edge. */
		--bleed: 0px;
	}
	.pane {
		flex: 1;
		min-width: 0;
	}
	@media (max-width: 1100px) {
		.tree {
			flex-basis: 230px;
		}
	}
	.readme {
		max-width: 76ch;
		padding: 6px var(--bleed) 0 0;
	}
	.file {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}
	header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 10px;
	}
	h2 {
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		overflow-wrap: anywhere;
	}
	h2.record-title {
		flex: 1 1 100%;
		font-size: 28px;
		line-height: 34px;
	}
	.about {
		flex: 1;
		min-width: 0;
		font-size: 15px;
		overflow-wrap: anywhere;
	}
	input {
		width: 76px;
		height: 36px;
		padding: 0 12px;
		border: 0;
		border-radius: 18px;
		background: var(--fill);
		color: var(--ink);
		font-size: 16px;
	}
	.code {
		margin: 0 calc(-1 * var(--bleed)) 0 calc(-1 * var(--gutter));
		overflow-x: auto;
		border-top: 1px solid var(--line);
	}
	ol {
		width: max-content;
		min-width: 100%;
		padding: 8px 0;
		list-style: none;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 20px;
		tab-size: 4;
	}
	li {
		display: flex;
		/* Long files stay quick to scroll. */
		content-visibility: auto;
		contain-intrinsic-height: auto 20px;
	}
	.marked,
	.marked .ln {
		background: color-mix(in srgb, var(--wait) 16%, var(--bg));
	}
	.ln {
		position: sticky;
		left: 0;
		flex: none;
		width: 54px;
		padding-right: 14px;
		background: var(--bg);
		color: var(--sec);
		text-align: right;
		text-decoration: none;
		user-select: none;
	}
	code {
		padding-right: 16px;
		font: inherit;
		white-space: pre;
	}
	:global(:not([data-ui='phone'])) .split .code {
		margin: 0;
		border: 0;
	}
	:global([data-ui='mac']) h2 {
		font-size: 17px;
	}
	:global([data-ui='mac']) .about {
		font-size: 14px;
	}
	:global([data-ui='mac']) input {
		height: 30px;
		font-size: 13px;
	}
</style>
