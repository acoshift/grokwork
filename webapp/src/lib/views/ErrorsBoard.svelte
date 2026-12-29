<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, exact, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ErrorList, ErrorRow } from '#lib/types.ts';
	import { Btn, Pop, Status, type Col } from '#lib/ui/index.ts';
	import ErrorView from './ErrorView.svelte';
	import RecordBoard from './RecordBoard.svelte';

	let { project }: { project: string } = $props();
	const src = $derived(param('src'));
	const list = new Resource<ErrorList>(() => withQuery(path('projects', project, 'errors'), { src, status: param('status'), sort: param('sort'), cursor: param('cursor') }));
	const now = $derived(src || list.data?.src || '');
	const rowSrc = (e: ErrorRow) => e.src || e.provider || now;
	const locator = (e: ErrorRow) => ({ location: e.location, name: e.resource ?? e.name });
	const key = (e: ErrorRow) => JSON.stringify([rowSrc(e), e.id, e.location ?? '', e.resource ?? e.name ?? '']);

	const any = { value: '', label: 'Any status' };
	const std = { value: '', label: 'Default order' };
	const statuses = $derived(
		now === 'sentry'
			? [any, { value: 'is:unresolved', label: 'Unresolved' }, { value: 'is:resolved', label: 'Resolved' }, { value: 'is:ignored', label: 'Ignored' }]
			: now === 'gcp'
				? [any]
				: [any, { value: 'open', label: 'Open' }, { value: 'resolved', label: 'Resolved' }]
	);
	const sorts = $derived(
		now === 'sentry'
			? [std, { value: 'date', label: 'Last seen' }, { value: 'new', label: 'Newest' }, { value: 'freq', label: 'Frequency' }, { value: 'user', label: 'Users' }]
			: now === 'gcp'
				? [std, { value: 'COUNT_DESC', label: 'Count' }, { value: 'LAST_SEEN_DESC', label: 'Last seen' }]
				: [std, { value: 'last_seen', label: 'Last seen' }, { value: 'count', label: 'Count' }]
	);
	const cols: Col<ErrorRow>[] = [
		{ label: 'Error', width: 50, text: (e) => e.title || e.name || e.id },
		{ label: 'Status', width: 12, status: true, text: (e) => (e.watch?.running ? 'investigating' : e.watch?.cause ? 'cause found' : e.status) },
		{ label: 'Count', width: 10, text: (e) => (e.count ? e.count.toLocaleString('en') : undefined), sort: (e) => -(e.count ?? 0), list: (e) => (e.count ? `${e.count.toLocaleString('en')} times` : undefined) },
		{ label: 'Where', width: 18, text: (e) => [e.location, e.resource].filter(Boolean).join(' / ') },
		{ label: 'Last seen', width: 10, text: (e) => ago(e.lastSeen, true) }
	];
	// A page, a status, or an order belongs to the source it was picked for.
	async function change(k: string, v: string) {
		if (k === 'src') for (const other of ['status', 'sort', 'sel']) await setParam(other, undefined);
		await setParam('cursor', undefined);
		await setParam(k, v);
	}
</script>

{#snippet controls()}
	{#if list.error && me.isAdmin}<Btn href={withQuery(path('projects', project, 'settings'), { pane: 'errors' })}>Error source settings</Btn>{/if}
	{#if (list.data?.sources?.length ?? 0) > 1}
		<Pop label="Source" value={now} options={(list.data?.sources ?? []).map((s) => ({ value: s.src, label: s.label || s.src }))} onpick={(v) => change('src', v)} />
	{/if}
	{#if statuses.length > 1}<Pop label="Status" value={param('status')} options={statuses} onpick={(v) => change('status', v)} />{/if}
	<Pop label="Order" value={param('sort')} options={sorts} onpick={(v) => change('sort', v)} />
{/snippet}

<RecordBoard title="Errors" one="error" icon="warn" {project} of={list} rows={(d) => d.errors ?? d.groups ?? []} {cols} {key} href={(e) => withQuery(path('projects', project, 'errors', rowSrc(e), e.id), locator(e))} {controls} empty="No errors match.">
	{#snippet detail(k)}
		{const row = $derived((list.data?.errors ?? list.data?.groups ?? []).find((e) => key(e) === k))}
		{#if row}<ErrorView {project} src={rowSrc(row)} id={row.id} {...locator(row)} pane />{/if}
	{/snippet}
	{#snippet above(d)}
		{#if d.watch}
			<div class="watch small sec">
				{#if d.watch.stopped}
					<Status text="Error watch stopped" as="warning" /><span>{d.watch.stopped}</span>
				{:else}
					<span>Error watch is on: {d.watch.started} of {plural(d.watch.limit, 'investigation')} in 24 hours</span>
					{#each d.watch.sources as s (s.src)}
						{#if s.error}<Status text="{s.label} does not answer" as="bad" /><span>{s.error}</span>{:else if s.checkedAt}<span title={exact(s.checkedAt)}>{s.label} checked {ago(s.checkedAt)}</span>{/if}
					{/each}
				{/if}
			</div>
		{/if}
	{/snippet}
	{#snippet below(d)}
		{#if d.nextCursor || param('cursor')}
			<div class="pager">
				{#if param('cursor')}<Btn onclick={() => setParam('cursor', undefined)}>First page</Btn>{/if}
				{#if d.nextCursor}<Btn onclick={() => setParam('cursor', d.nextCursor)}>Next page</Btn>{/if}
			</div>
		{/if}
	{/snippet}
</RecordBoard>

<style>
	.watch {
		display: flex;
		flex-wrap: wrap;
		gap: 4px 12px;
		padding: 10px 16px;
	}
	.pager {
		display: flex;
		justify-content: center;
		gap: 8px;
		padding: 16px;
	}
</style>
