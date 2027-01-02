<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, label, person, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployList, DeployPreview, DeployPreviewService } from '#lib/types.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { Btn, Empty, Field, Page, Row, Section, Segmented, State, Toggle } from '#lib/ui/index.ts';
	import { envOrder } from './deploys.ts';
	import { repoParam, repoSlug } from './repo';
	// Starts a deploy of one service, or of several at the same commit, and says before
	// that what would go out.
	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'deploys'));
	const where = $derived(repoParam());
	const list = new Resource<DeployList>(() => withQuery(base, where), { live: ['config'] });
	const d = $derived(list.data);
	const back = $derived(withQuery(base, { repo: repoSlug(where.owner, where.repo) }));

	const can = (service: string, e: string) => !!d?.canDeploy?.[e] && !!d.rows?.find((r) => r.service === service)?.cells?.some((c) => c.env === e && c.deployable);
	const envs = $derived(me.canDeploy && d?.deployEnabled && !d.notConfigured ? envOrder((d.environments ?? []).filter((e) => d.rows?.some((r) => can(r.service, e)))) : []);
	const first = param('service');

	// Until somebody picks one: the last environment on the way to production that needs
	// no care, or the one that the link names.
	let pickedEnv = $state<string>();
	const env = $derived(pickedEnv ?? envs.find((e) => e === param('env')) ?? envs.findLast((e) => !d?.gated?.[e] && (!first || can(first, e))) ?? envs[0] ?? '');
	let pickedServices = $state.raw<string[]>();
	const picked = $derived(pickedServices ?? (first ? [first] : d?.rows?.length === 1 ? [d.rows[0].service] : []));
	const gated = $derived(!!d?.gated?.[env]);
	const choices = $derived((d?.rows ?? []).map((r) => r.service).filter((s) => can(s, env)));
	const chosen = $derived(choices.filter((s) => picked.includes(s)));

	// A gated environment takes the main branch, and exactly the commit that is shown here.
	let typed = $state<string>();
	const ref = $derived(gated ? (d?.ref ?? '') : (typed ?? d?.ref ?? '').trim());
	let asked = $state<string>();
	$effect(() => {
		const r = ref;
		const t = setTimeout(() => (asked = r), typed === undefined || gated ? 0 : 600);
		return () => clearTimeout(t);
	});
	const preview = new Resource<DeployPreview>(() => (env && asked && d ? withQuery(base + '/preview', { env, ref: asked, owner: d.owner, repo: d.repo }) : null), { live: ['deploy'] });
	// Never the answer about another choice, which stays until the new one is here.
	const p = $derived(asked === ref && preview.data?.env === env && preview.data.ref === ref ? preview.data : undefined);
	const at = (service: string) => p?.services.find((s) => s.service === service);

	function behind(s: DeployPreviewService | undefined) {
		if (!s) return '';
		if (!s.live) return s.liveUnknown ? 'What is live is not known' : 'Nothing is live';
		const news = s.ahead === undefined ? '' : s.ahead || s.behind ? [s.ahead ? `${plural(s.ahead, 'commit')} to go out` : '', s.behind ? `${plural(s.behind, 'live commit')} would go away` : ''].filter(Boolean).join(', ') : 'nothing new';
		return [`${s.live.shortSha} is live`, news].filter(Boolean).join(', ');
	}
	const news = $derived(p?.commits.filter((c) => c.services.some((s) => chosen.includes(s))) ?? []);
	const lost = $derived(chosen.filter((s) => at(s)?.behind));

	const what = $derived(chosen.length > 1 ? plural(chosen.length, 'service') : chosen[0] || project);
	async function deploy() {
		// Read before the question: the preview goes on while it is open, and the commit
		// that goes out must be the one that was agreed to.
		const services = chosen;
		const body = {
			...(services.length === 1 ? { service: services[0] } : { services }),
			env,
			ref,
			owner: d?.owner,
			repo: d?.repo,
			...(gated ? { expectSha: p?.sha } : {})
		};
		const to = back;
		const message = lost.length
			? `Commits that are live in ${lost.join(', ')} would go away, because ${ref} does not have them.`
			: `${p?.shortSha || sha7(p?.sha)} goes out. If the branch has moved since, the deploy is refused.`;
		if ((gated || lost.length) && !(await dialogs.confirm({ title: `Deploy ${what} to ${env}?`, message, ok: 'Deploy' }))) return;
		const r = await post<{ runId?: string }>(base, body);
		if (services.length > 1) dialogs.say(`${plural(services.length, 'deploy')} started.`);
		await open(services.length === 1 && r.runId ? path('projects', project, 'deploys', r.runId) : to);
	}
</script>

{#snippet main()}
	<Btn
		primary
		disabled={!chosen.length || !ref || (!p && (gated || !preview.error))}
		onclick={deploy}>{chosen.length ? `Deploy ${what} to ${env}` : 'Pick a service'}</Btn
	>
{/snippet}

<Page title="New deploy" subtitle="In {project}" {back} main={envs.length ? main : undefined}>
	<State of={list}>
		{#snippet children()}
			{#if !envs.length}<Empty title="Nothing to deploy here" text="Either this project has no pipeline yet, or you may not deploy it." />
			{:else}
				<div class="form">
					<Section title="Services">
						{#snippet actions()}{#if choices.length > 1}<Btn onclick={() => (pickedServices = chosen.length === choices.length ? [] : choices)}>{chosen.length === choices.length ? 'None' : 'All'}</Btn>{/if}{/snippet}
						{#each choices as s (s)}
							<div class="service row"><Toggle label={s || project} help={behind(at(s))} bind:checked={() => picked.includes(s), (on) => (pickedServices = on ? [...picked, s] : picked.filter((x) => x !== s))} /></div>
						{/each}
					</Section>
					<div class="where">
						{#if envs.length > 4}<Field label="Where" options={envs} bind:value={() => env, (v) => (pickedEnv = v)} />
						{:else}<strong>Where</strong><Segmented label="Where" options={envs.map((e) => ({ value: e, label: label(e) }))} value={env} onpick={(v) => (pickedEnv = v)} />{/if}
					</div>
					{#if !gated}<Field label="Branch, tag, or commit" mono bind:value={() => typed ?? d?.ref ?? '', (v) => (typed = v)} />{/if}
					<Section title="What goes out" foot={p?.clipped ? 'There are more commits than these.' : undefined}>
						{#if p}
							<p>{p.ref} at <span class="mono">{p.shortSha || sha7(p.sha)}</span>{#if p.subject && !news.length}, {p.subject}{/if}.{#if gated}{' '}If the branch moves before you press Deploy, it is refused.{/if}</p>
							{#if lost.length}<p class="wait">Commits that are live in {lost.join(', ')} are not in it, and would go away.</p>{/if}
							{#each news as c (c.sha)}<Row title={c.subject || sha7(c.sha)} sub={[person(c.authorName), ago(c.authorDate, true), chosen.length > 1 && c.services.length < chosen.length ? `only new in ${c.services.join(', ')}` : ''].filter(Boolean).join(', ')} href={withQuery(path('projects', project, 'commits', c.sha), { repo: repoSlug(d?.owner, d?.repo) })} />
							{:else}{#if chosen.length && chosen.every((s) => at(s)?.ahead === 0)}<p class="sec">Nothing new. The same code goes out again.</p>{/if}{/each}
						{:else if preview.error}<p class="del">{preview.error}</p>
						{:else}<p class="sec" role="status">Looking…</p>{/if}
					</Section>
				</div>
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.form {
		display: flex;
		flex-direction: column;
		gap: 28px;
		max-width: 720px;
	}
	.where {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 8px;
	}
	strong {
		font-size: 15px;
		font-weight: 600;
	}
	p {
		padding-right: var(--bleed);
	}
	.wait {
		color: var(--wait);
	}
	.service {
		padding: 6px var(--bleed) 6px 0;
	}
	.service + .service {
		border-top: 1px solid var(--line);
	}
</style>
