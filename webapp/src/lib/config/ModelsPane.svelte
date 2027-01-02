<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { plural } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Btn, Row, Section, Status } from '#lib/ui/index.ts';
	import Limits from './Limits.svelte';
	import ModelGrid from './ModelGrid.svelte';
	import { AGENTS, autoOf, modelName, modelsOf, notUsed, offModels, split, strings } from './models';
	import { JOBS, type Conf } from './schema';

	let { conf, reload }: { conf: Conf; reload: () => Promise<unknown> } = $props();

	interface Job {
		id: string;
		title: string;
		model: string;
		/** Something is wrong with it. */
		problem?: string;
		/** A second line in the list, and the last column of the table. */
		more?: string;
		order: string;
	}
	const KEYS: Record<string, [string, string, string?]> = {
		quick: ['quickReviewModel', 'Off', 'quickReviewBackupModels'],
		deep: ['reviewModel', 'Same as Tasks', 'reviewBackupModels'],
		ask: ['askModel', 'Same as Deep reviews', 'askBackupModels'],
		agent: ['projectAgentModel', 'Same as Tasks'],
		titles: ['summarizeModel', 'Same as Tasks', 'summarizeBackupModels']
	};
	const names = (v: unknown) => strings(v).map(modelName).join(', ');
	const jobs = $derived(
		JOBS.map((j): Job => {
			if (j.id === 'tasks') {
				const model = String(conf.model ?? '');
				if (model !== 'auto') return { id: j.id, title: j.title, model: model ? modelName(model) : '', problem: model ? notUsed(conf, model) : 'Not set, so nothing can start', order: 'None' };
				const order = strings(autoOf(conf).standard);
				return { id: j.id, title: j.title, model: 'Auto, by how hard the task is', more: order.length ? `Usually ${modelName(order[0])}` : undefined, order: names(order) };
			}
			const [key, unset, backups] = KEYS[j.id];
			const model = String(conf[key] ?? '');
			const compact = Number(conf.projectAgentCompactTokens ?? 0);
			const chat = j.id === 'agent' ? `Summarizes a chat ${compact ? `at about ${compact.toLocaleString('en')} tokens` : 'when it is almost full'}` : undefined;
			const order = backups ? names(conf[backups]) : '';
			return { id: j.id, title: j.title, model: model ? modelName(model) : unset, problem: notUsed(conf, model), more: chat ?? (order && `Then ${order}`), order: chat ?? (order || 'None') };
		})
	);
	const count = (agent: string) => {
		const mine = modelsOf(conf).filter((m) => m.agent === agent);
		const off = mine.filter((m) => offModels(conf).includes(m.value)).length;
		const n = new Set(mine.map((m) => split(m.value).base)).size;
		return n ? `${plural(n, 'model')}, ${off ? `${plural(off, 'choice')} off` : 'all on'}` : 'No models';
	};
	const href = (at: string) => to('/config', { pane: 'models', at });
	let adding = $state<Record<string, boolean>>({});
</script>

{#snippet who()}
	<Section title="Who does what">
		{#if device.mac}
			<table>
				<thead><tr><th scope="col">Job</th><th scope="col">Model</th><th scope="col">Order or backups</th><th><span class="sr">Change</span></th></tr></thead>
				<tbody>
					{#each jobs as j (j.id)}
						<tr>
							<th scope="row">{j.title}</th>
							<td>{j.id === 'tasks' && j.model.startsWith('Auto') ? 'Auto' : j.model} {#if j.problem}<Status text={j.problem} as="warning" />{/if}</td>
							<td class="sec">{j.order}</td>
							<td class="go"><Btn href={href(j.id)} label="Change {j.title}">Change</Btn></td>
						</tr>
					{/each}
				</tbody>
			</table>
		{:else}
			{#each jobs as j (j.id)}
				<Row title={j.title} href={href(j.id)}>
					<span class="sub">{j.model} {#if j.problem}<Status text={j.problem} as="warning" />{/if}</span>
					{#if j.more}<span class="sub">{j.more}</span>{/if}
				</Row>
			{/each}
		{/if}
	</Section>
{/snippet}

{#if device.phone}
	<Limits {conf} />
	{@render who()}
	<Section title="Models people can choose">
		{#each AGENTS as a (a)}<Row title={a} sub={count(a)} href={href(a.toLowerCase())} />{/each}
	</Section>
{:else}
	<div class="top">
		{@render who()}
		<Limits {conf} />
	</div>
	<Section title="Models people can choose">
		<p class="sec small">{device.mac ? 'Click' : 'Tap'} to turn an effort on or off. People can choose the ones with a tick. Sessions keep a model that is turned off or removed.</p>
		<div class="agents">
			{#each AGENTS as a (a)}
				<div class="agent">
					<header>
						<h3>{a} <span class="sec">{new Set(modelsOf(conf).filter((m) => m.agent === a).map((m) => split(m.value).base)).size}</span></h3>
						<Btn icon="plus" label="Add a {a} model" onclick={() => void (adding[a] = true)} />
					</header>
					<ModelGrid agent={a} {conf} {reload} few={6} bind:adding={() => !!adding[a], (v) => (adding[a] = v)} />
				</div>
			{/each}
		</div>
	</Section>
{/if}
<Section title="On this server">
	<Row title="Programs" sub="Where the Grok, Claude, and Gemini programs are" href={href('programs')} />
</Section>

<style>
	.top {
		display: flex;
		flex-wrap: wrap;
		gap: 26px 48px;
	}
	.top > :global(:first-child) {
		flex: 999 1 540px;
	}
	.top > :global(:last-child) {
		flex: 1 1 290px;
	}
	.sub {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th,
	td {
		padding: 7px 12px 7px 0;
		text-align: left;
		font-weight: 400;
		line-height: 20px;
	}
	thead th {
		font-size: 13px;
		color: var(--sec);
	}
	tbody tr {
		border-top: 1px solid var(--line);
	}
	tbody th {
		font-weight: 500;
	}
	.go {
		width: 1%;
		padding-right: 0;
	}
	.agents {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(290px, 1fr));
		gap: 26px 40px;
		padding: 14px var(--bleed) 0 0;
	}
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	h3 {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	h3 span {
		font-weight: 400;
	}
</style>
