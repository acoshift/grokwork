<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, exact, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ErrorList, ErrorRow, ErrorWatch } from '#lib/types.ts';
	import { Btn, Pop, Row, Section, type Col } from '#lib/ui/index.ts';
	import { deployMissed, deployName, deployState } from './actions.ts';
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
	const word = (e: ErrorRow) => (e.status === 'resolved' ? 'Resolved' : e.watch?.running ? 'Investigating' : e.watch?.cause ? 'Cause found' : e.status);
	const tone = (e: ErrorRow) => (e.status === 'resolved' ? 'good' : e.watch?.running ? 'active' : e.watch?.cause ? 'warning' : 'neutral');
	const times = (e: ErrorRow) => (e.count === 1 ? 'once' : e.count ? `${e.count.toLocaleString('en')} times` : undefined);
	const settings = $derived(withQuery(path('projects', project, 'settings'), { pane: 'errors' }));
	const wrong = (w: ErrorWatch) => !!w.stopped || w.sources.some((s) => s.error) || !!w.workflows?.some(deployMissed);
	const flows = (w: ErrorWatch) => (w.stopped ? [] : (w.workflows ?? []));
	const cols: Col<ErrorRow>[] = [
		{ label: 'Error', width: 50, text: (e) => e.title || e.name || e.id },
		{ label: 'Status', width: 12, status: true, text: word, tone },
		{ label: 'Count', width: 10, text: (e) => (e.count ? e.count.toLocaleString('en') : undefined), sort: (e) => -(e.count ?? 0), list: times },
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
	{#if list.error && me.isAdmin}<Btn href={settings}>Error source settings</Btn>{/if}
	{#if (list.data?.sources?.length ?? 0) > 1}
		<Pop label="Source" value={now} options={(list.data?.sources ?? []).map((s) => ({ value: s.src, label: s.label || s.src }))} onpick={(v) => change('src', v)} />
	{/if}
	{#if statuses.length > 1}<Pop label="Status" value={param('status')} options={statuses} onpick={(v) => change('status', v)} />{/if}
	<Pop label="Order" value={param('sort')} options={sorts} onpick={(v) => change('sort', v)} />
{/snippet}

{#snippet edit()}<Btn href={settings}>Change</Btn>{/snippet}
{#snippet watch(w: ErrorWatch)}
	<Section title="Error watch">
		<Row title={w.stopped ? 'Stopped' : 'On'} sub={w.stopped || `${w.started} of ${plural(w.limit, 'investigation')} in 24 hours`} end={me.isAdmin ? edit : undefined} />
		{#each w.stopped ? [] : w.sources as s (s.src)}
			{#if s.error}<Row title={s.label} status="Does not answer" tone="bad" sub={s.error} />
			{:else if s.checkedAt}<Row title={s.label}>{#snippet meta()}<span title={exact(s.checkedAt)}>checked {ago(s.checkedAt, true)}</span>{/snippet}</Row>{/if}
		{/each}
		{#each flows(w) as d (`${d.repo}/${d.workflow} ${d.env}`)}
			{const s = $derived(deployState(d, true))}
			<Row title={deployName(d)} status={s.status} tone={s.tone} sub={s.text} />
		{/each}
	</Section>
{/snippet}

<RecordBoard title="Errors" one="error" icon="warn" {project} of={list} rows={(d) => d.errors ?? d.groups ?? []} {cols} {key} href={(e) => withQuery(path('projects', project, 'errors', rowSrc(e), e.id), locator(e))} {controls} empty="No errors match.">
	{#snippet detail(k)}
		{const row = $derived((list.data?.errors ?? list.data?.groups ?? []).find((e) => key(e) === k))}
		{#if row}<ErrorView {project} src={rowSrc(row)} id={row.id} {...locator(row)} pane />{/if}
	{/snippet}
	{#snippet above(d)}{#if d.watch && wrong(d.watch)}{@render watch(d.watch)}{/if}{/snippet}
	{#snippet below(d)}
		{#if d.nextCursor || param('cursor')}
			<div class="pager">
				{#if param('cursor')}<Btn onclick={() => setParam('cursor', undefined)}>First page</Btn>{/if}
				{#if d.nextCursor}<Btn onclick={() => setParam('cursor', d.nextCursor)}>Next page</Btn>{/if}
			</div>
		{/if}
		{#if d.watch && !wrong(d.watch)}{@render watch(d.watch)}{/if}
	{/snippet}
</RecordBoard>

<style>
	.pager {
		display: flex;
		justify-content: center;
		gap: 8px;
	}
</style>
