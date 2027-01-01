<script lang="ts">
	import { post } from '#lib/api.ts';
	import { plural } from '#lib/format.ts';
	import { Btn, Field, FormSheet, Toggle } from '#lib/ui/index.ts';

	interface Result {
		name: string;
		effort: string;
		ok: boolean;
		error?: string;
	}
	// Adds a model that a program knows and Grok Work does not. It is tested first,
	// because only the program can say whether its account may use it.
	let { agents, saved }: { agents: string[]; saved: () => Promise<unknown> } = $props();

	const OTHER = '…';
	const EFFORTS = [
		['low', 'Low'],
		['medium', 'Medium'],
		['high', 'High'],
		['xhigh', 'Extra high'],
		['max', 'Max']
	];
	let open = $state(false);
	let agent = $state('');
	let picked = $state('');
	let typed = $state('');
	let efforts = $state<string[]>([]);
	let results = $state<Record<string, Result>>({});
	let list = $state.raw<{ agent: string; models: string[]; listed: string[]; error?: string }>();

	const mine = $derived(list?.agent === agent ? list : undefined);
	const loading = $derived(open && agent !== 'Claude' && !mine);
	const offered = $derived(mine?.models.filter((m) => !mine.listed.includes(m)) ?? []);
	const hidden = $derived.by(() => {
		if (!mine?.listed.length) return undefined;
		if (!offered.length) return `Every model that ${agent} offers is in your list already.`;
		return `${agent} has ${plural(mine.listed.length, 'more model')}, not shown here because ${mine.listed.length === 1 ? 'it is' : 'they are'} in your list already.`;
	});
	const byHand = $derived(!offered.length || picked === OTHER);
	const model = $derived((byHand ? typed : picked).trim());
	// One without an effort leaves it to the program.
	const wants = $derived(agent === 'Gemini' || !efforts.length ? [''] : EFFORTS.map(([v]) => v).filter((v) => efforts.includes(v)));
	const failed = $derived(wants.filter((e) => results[e] && !results[e].ok));

	async function load(a: string) {
		agent = a;
		picked = typed = '';
		results = {};
		if (a === 'Claude' || list?.agent === a) return;
		let next: typeof list;
		try {
			next = { agent: a, ...(await post<{ models: string[]; listed: string[] }>('/config/model-list', { agent: a })) };
		} catch (err) {
			next = { agent: a, models: [], listed: [], error: err instanceof Error ? err.message : String(err) };
		}
		if (agent === a) list = next;
	}
	function show() {
		efforts = [];
		list = undefined;
		open = true;
		void load(agents[0]);
	}
	async function submit() {
		const body = (e: string[]) => ({ agent, model, efforts: e.filter(Boolean) });
		const untested = wants.filter((e) => !results[e]);
		if (untested.length) {
			const r = await post<{ results: Result[] }>('/config/model-test', body(untested));
			results = { ...results, ...Object.fromEntries(r.results.map((x) => [x.effort, x])) };
			if (failed.length) throw new Error('The test did not work. Nothing was added.');
		}
		await post('/config/model-add', body(wants));
		await saved();
	}
	const help = $derived(
		loading
			? `Asking the ${agent} program for its models…`
			: mine?.error
				? `The ${agent} program did not give its list: ${mine.error}`
				: !offered.length && hidden
				? `${hidden} You can still type a name.`
				: agent === 'Claude'
					? 'The name that Claude Code knows, such as claude-opus-5-6.'
					: `The name that the ${agent} program knows, without the effort.`
	);
</script>

<Btn onclick={show}>Add model…</Btn>
<FormSheet title="Add a model" ok={failed.length ? 'Add anyway' : 'Test and add'} disabled={!model} done="Model added. Set its price in Model prices." bind:open {submit}>
	<Field label="Program" options={agents} bind:value={() => agent, (v) => void load(v)} />
	{#if offered.length}
		<Field label="Model" options={[{ value: '', label: 'Choose a model' }, ...offered.map((m) => ({ value: m, label: m })), { value: OTHER, label: 'Type another name…' }]} bind:value={() => picked, (v) => ((picked = v), (results = {}))} help={hidden} />
	{/if}
	{#if byHand}<Field label={offered.length ? 'Name' : 'Model'} mono bind:value={() => typed, (v) => ((typed = v), (results = {}))} {help} />{/if}
	{#if agent !== 'Gemini'}
		<div class="efforts" role="group" aria-label="Effort">
			<span class="sec small">Effort. Each level becomes a choice in the menus. Turn none on if the model has no levels.</span>
			{#each EFFORTS as [value, label] (value)}
				<Toggle {label} bind:checked={() => efforts.includes(value), (on) => (efforts = on ? [...efforts, value] : efforts.filter((e) => e !== value))} />
			{/each}
		</div>
	{/if}
	{#each wants as e (e)}
		{const r = $derived(results[e])}
		{#if r}<p class={['small', { bad: !r.ok }]}>{r.name}: {r.ok ? 'works' : r.error}</p>{/if}
	{/each}
	<p class="sec small">The test sends one short message{agent === 'Gemini' ? '' : ' for each effort'}. That uses a little of the plan.</p>
</FormSheet>

<style>
	.efforts {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.bad {
		color: var(--red);
		overflow-wrap: anywhere;
	}
</style>
