<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { bytes, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CodeEntry, CodeList, CodeRead, ProjectOverview } from '#lib/types.ts';
	import { Btn, Empty, Icon, Menu, Page, Pop, Search, State } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { repoParam, repoSlug } from './repo';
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
	const entries = $derived((q ? list.data?.matches?.map((m): CodeEntry => ({ name: m.path || m.name, path: m.path || m.name })) : (list.data?.entries ?? list.data?.files)) ?? []);
	const refs = $derived([...(list.data?.branches ?? []), ...(list.data?.tags ?? []).map((t) => ({ value: t.ref, label: t.label || t.ref }))]);
	const lines = $derived(read.data?.tokens ?? read.data?.content?.replace(/\n$/, '').split('\n').map((t) => [['', t]]) ?? []);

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

{#snippet controls()}
	{#if refs.length}<Pop label="Branch or tag" options={refs} value={param('ref') || list.data?.ref || ''} onpick={(v) => jump('ref', v)} />{/if}
	{#if list.data?.commits?.length}
		<Pop
			label="Commit"
			value={param('commit')}
			options={[{ value: '', label: 'Latest' }, ...list.data.commits.map((c) => ({ value: c.sha, label: `${c.short || sha7(c.sha)} ${c.subject ?? ''}` }))]}
			onpick={(v) => jump('commit', v)}
		/>
	{/if}
	<RepoPick repos={overview.data?.githubRepos} />
	<Search label="Find a file" value={q} onsearch={(v) => setParam('q', v)} />
{/snippet}

{#snippet tree()}
	<State of={list}>
		{#snippet children(data)}
			<nav aria-label="Files">
				{#if dir && !q}
					<a href={link({ path: dir.split('/').slice(0, -1).join('/') })}><Icon name="back" size={15} /><span class="trunc">{dir}</span></a>
				{/if}
				{#each entries as e (e.path)}
					{const folder = $derived(e.kind === 'dir')}
					<a href={folder ? link({ path: e.path ?? '', q: '' }) : link({ file: e.path ?? '' })} class={{ on: e.path === file }} aria-current={e.path === file ? 'true' : undefined}>
						<span class={{ sec: !folder }}><Icon name={folder ? 'folder' : 'code'} size={16} weight={1.6} /></span>
						<span class="grow name">{e.name}</span>
						{#if !folder && !q}<span class="sec small">{e.meta || (e.size !== undefined && e.size >= 0 ? bytes(e.size) : '')}</span>{/if}
					</a>
				{:else}<Empty title={q ? 'No file matches' : 'Empty folder'} />{/each}
			</nav>
			{#if data.queryNote}<p class="sec small inset">{data.queryNote}</p>
			{:else if q && data.queryClipped}<p class="sec small inset">Showing {data.queryShown} of {data.queryTotal}.</p>
			{:else if data.clipped}<p class="sec small inset">Showing {entries.length} of {data.total}.</p>{/if}
		{/snippet}
	</State>
{/snippet}

{#snippet source()}
	<State of={read}>
		{#snippet children(f)}
			{const note = $derived(special(f))}
			<div class="file">
				<header>
					<strong class="grow name">{f.path ?? file}</strong>
					<span class="sec small">{[lines.length && !note ? plural(lines.length, 'line') : '', bytes(f.size)].filter(Boolean).join(', ')}</span>
					<Btn icon="copy" plain label="Copy path" done="Path copied." onclick={() => navigator.clipboard.writeText(f.path ?? file)} />
				</header>
				{#if note}<p class="sec note">{note}</p>
				{:else}
					{#if f.lfs}<p class="sec note">A Git LFS pointer. The real contents are not in this view.</p>{/if}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<div class="code" tabindex="0" role="region" aria-label="Contents of {f.path}">
						<ol>{#each lines as line, i (i)}<li><code>{#each line as t, j (j)}{#if t[0]}<span class={t[0]}>{t[1]}</span>{:else}{t[1]}{/if}{/each}{'\n'}</code></li>{/each}</ol>
					</div>
				{/if}
			</div>
		{/snippet}
	</State>
{/snippet}

<Page
	title={device.phone && file ? (file.split('/').pop() ?? '') : 'Code'}
	subtitle={param('commit') ? `${project} at ${sha7(param('commit'))}` : project}
	back={device.phone ? (file ? withQuery(base, { ref: param('ref'), commit: param('commit'), repo: slug, path: dir, q }) : path('projects', project)) : undefined}
	inline={device.phone && !!file}
	controls={device.phone && file ? undefined : controls}
	flush
	wide
>
	{#snippet actions()}
		{#if me.isMember}
			<Menu
				label="Code actions"
				items={[
					{
						label: 'Fetch from remote',
						icon: 'download',
						done: 'Up to date with the remote.',
						onclick: () => act(async () => (await post(base + '/fetch', { ...at }), list.reload()))
					}
				]}
			/>
		{/if}
	{/snippet}
	{#if device.phone}
		{#if file}{@render source()}{:else}{@render tree()}{/if}
	{:else}
		<div class="split">
			<div class="tree">{@render tree()}</div>
			<div class="pane">{#if file}{@render source()}{:else}<Empty icon="code" title="No file selected" />{/if}</div>
		</div>
	{/if}
</Page>

<style>
	nav {
		display: flex;
		flex-direction: column;
		border-radius: var(--radius);
		background: var(--cell);
		overflow: clip;
	}
	a {
		display: flex;
		align-items: center;
		gap: 9px;
		min-height: 44px;
		padding: 6px 16px;
		text-decoration: none;
	}
	a + a {
		border-top: 0.5px solid var(--line);
	}
	a > span:first-child {
		display: flex;
	}
	.name {
		overflow-wrap: anywhere;
	}
	.on {
		background: var(--sel);
	}
	.split {
		display: flex;
		align-items: flex-start;
		gap: 18px;
	}
	.tree {
		flex: 0 0 280px;
		min-width: 0;
	}
	.pane {
		flex: 1;
		min-width: 0;
	}
	.file {
		border-radius: var(--radius);
		background: var(--cell);
		overflow: clip;
	}
	header {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 8px 10px 8px 16px;
		border-bottom: 0.5px solid var(--line);
	}
	.note {
		padding: 16px;
	}
	.code {
		overflow-x: auto;
	}
	ol {
		width: max-content;
		min-width: 100%;
		padding: 8px 0;
		list-style: none;
		counter-reset: n;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 18px;
		tab-size: 4;
	}
	li {
		display: flex;
		counter-increment: n;
		/* Long files stay quick to scroll. */
		content-visibility: auto;
		contain-intrinsic-height: auto 18px;
	}
	li::before {
		content: counter(n);
		position: sticky;
		left: 0;
		flex: none;
		width: 52px;
		padding-right: 12px;
		background: var(--cell);
		color: var(--ter);
		text-align: right;
		user-select: none;
	}
	code {
		padding-right: 16px;
		font: inherit;
		white-space: pre;
	}
	.kw {
		color: var(--purple);
	}
	.str {
		color: var(--green);
	}
	.com {
		color: var(--sec);
	}
	.num {
		color: var(--orange);
	}
	.typ {
		color: var(--blue);
	}
	@media (hover: hover) {
		a:hover {
			background: var(--fill);
		}
	}
	:global([data-ui='mac']) .split {
		align-items: stretch;
		gap: 0;
		min-height: calc(100dvh - 52px);
	}
	:global([data-ui='mac']) .tree {
		flex-basis: 260px;
		padding: 8px;
		border-right: 0.5px solid var(--line);
	}
	:global([data-ui='mac']) nav {
		border-radius: 0;
	}
	:global([data-ui='mac']) a {
		min-height: 26px;
		padding: 2px 8px;
		border-radius: 6px;
		border: 0;
	}
	:global([data-ui='mac']) .file {
		border-radius: 0;
	}
</style>
