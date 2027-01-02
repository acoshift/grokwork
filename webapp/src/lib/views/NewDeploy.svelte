<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { plural, sha7 } from '#lib/format.ts';
	import { open as go } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CommitList, DeployLane, DeployList } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Row, Section, Segmented, Toggle } from '#lib/ui/index.ts';
	import { envOrder } from './deploys.ts';
	// Starts a deploy of one service, or of several at the same commit.
	let { project, d, lanes, ondone }: { project: string; d: DeployList; lanes: DeployLane[]; ondone: () => unknown } = $props();
	const base = $derived(path('projects', project, 'deploys'));

	const can = (service: string, e: string) => !!d.canDeploy?.[e] && !!d.rows?.find((r) => r.service === service)?.cells?.some((c) => c.env === e && c.deployable);
	const envs = $derived(envOrder((d.environments ?? []).filter((e) => d.rows?.some((r) => can(r.service, e)))));

	let open = $state(false);
	let env = $state('');
	let picked = $state.raw<string[]>([]);
	let ref = $state('');
	let sha = $state('');
	/** Opens it with one service chosen, or with none. */
	export function ask(service?: string) {
		env = envs.findLast((e) => !d.gated?.[e] && (!service || can(service, e))) ?? envs.find((e) => !service || can(service, e)) ?? '';
		const only = d.rows?.length === 1 ? d.rows[0].service : undefined;
		picked = [service ?? only].filter((s) => s !== undefined);
		ref = d.ref ?? '';
		// The commit on screen now. A gated environment deploys exactly that one.
		sha = d.sha ?? '';
		open = true;
	}
	const gated = $derived(!!d.gated?.[env]);
	const choices = $derived((d.rows ?? []).map((r) => r.service).filter((s) => can(s, env)));
	const chosen = $derived(choices.filter((s) => picked.includes(s)));
	const lane = (s: string) => lanes.find((l) => l.service === s && l.env === env);
	const live = (s: string) => {
		const l = lane(s);
		return l?.hasCurrent ? `${l.shortSha || sha7(l.sha)} is live` : l?.currentUnknown ? '' : 'Nothing is live';
	};

	// What is new since the chosen service that is furthest behind. Only said when its
	// live commit is among the newest ones of the branch.
	const main = $derived(gated || ref.trim() === (d.ref ?? ''));
	const commits = new Resource<CommitList>(() => (open && main && d.ref ? withQuery(path('projects', project, 'commits'), { ref: d.ref, owner: d.owner, repo: d.repo }) : null));
	const news = $derived.by(() => {
		const all = commits.data?.commits ?? [];
		const from = all.findIndex((c) => c.sha === sha);
		const ends = chosen.map((s) => ({ s, at: all.findIndex((c) => !!lane(s)?.sha && c.sha.startsWith(lane(s)!.sha!)) }));
		if (!main || from < 0 || !ends.length || ends.some((e) => e.at < from)) return;
		const last = ends.reduce((a, b) => (b.at > a.at ? b : a));
		return { service: last.s, commits: all.slice(from, last.at) };
	});

	async function deploy() {
		const r = await post<{ runId?: string }>(base, {
			...(chosen.length === 1 ? { service: chosen[0] } : { services: chosen }),
			env,
			ref: gated ? d.ref : ref.trim(),
			owner: d.owner,
			repo: d.repo,
			...(gated ? { expectSha: sha } : {})
		});
		if (chosen.length === 1 && r.runId) await go(path('projects', project, 'deploys', r.runId));
		else await ondone();
	}
</script>

<FormSheet title="New deploy" ok={chosen.length ? `Deploy ${chosen.length > 1 ? plural(chosen.length, 'service') : chosen[0] || project} to ${env}` : 'Deploy'} disabled={!chosen.length || (!gated && !ref.trim())} done={chosen.length > 1 ? `${plural(chosen.length, 'deploy')} started.` : undefined} bind:open submit={deploy}>
	{#if envs.length > 4}<Field label="Where" options={envs} bind:value={env} />
	{:else}<div class="where"><strong>Where</strong><Segmented label="Where" options={envs.map((e) => ({ value: e, label: e }))} value={env} onpick={(v) => (env = v)} /></div>{/if}
	<Section title="Services">
		{#snippet actions()}{#if choices.length > 1}<Btn onclick={() => (picked = chosen.length === choices.length ? [] : choices)}>{chosen.length === choices.length ? 'None' : 'All'}</Btn>{/if}{/snippet}
		{#each choices as s (s)}
			<div class="service row"><Toggle label={s || project} help={live(s)} bind:checked={() => picked.includes(s), (on) => (picked = on ? [...picked, s] : picked.filter((x) => x !== s))} /></div>
		{/each}
	</Section>
	<Section title="What goes out">
		{#if gated}<p>{d.ref} at <span class="mono">{sha7(sha)}</span>{#if news}, {plural(news.commits.length, 'commit')} newer than {news.service || project}{/if}. If the branch has moved since, the deploy is refused.</p>
		{:else}
			<Field label="Branch, tag, or commit" mono bind:value={ref} help={main && sha ? `Now at ${sha7(sha)}${news ? `, ${plural(news.commits.length, 'commit')} newer than ${news.service || project}` : ''}.` : undefined} />
		{/if}
		{#each news?.commits.slice(0, 5) ?? [] as c (c.sha)}<Row title={c.subject} sub={c.authorName} />{/each}
		{#if (news?.commits.length ?? 0) > 5}<Row sub="And {news!.commits.length - 5} more." />{/if}
	</Section>
</FormSheet>

<style>
	.where {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	strong {
		font-size: 15px;
		font-weight: 600;
	}
	.service {
		padding: 6px 0;
	}
	.service + .service {
		border-top: 1px solid var(--line);
	}
</style>
