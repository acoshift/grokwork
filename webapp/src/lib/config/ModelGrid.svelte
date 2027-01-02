<script lang="ts">
	import { post } from '#lib/api.ts';
	import { plural } from '#lib/format.ts';
	import { Btn, Empty, FormSheet, TickGrid, Toggle } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import ModelAdd from './ModelAdd.svelte';
	import { baseName, EFFORTS, modelName, modelsOf, offModels, split, usesOf, type Model } from './models';
	import type { Conf } from './schema';

	// The models of one program, with a tick for each effort that people can choose.
	interface Props {
		agent: string;
		conf: Conf;
		reload: () => Promise<unknown>;
		/** Shows this many, and the others when asked. */
		few?: number;
		/** The buttons are on the page already. */
		bare?: boolean;
		/** Set from outside to open the two sheets. */
		adding?: boolean;
		removing?: boolean;
	}
	let { agent, conf, reload, few, bare, adding = $bindable(false), removing = $bindable(false) }: Props = $props();

	const mine = $derived(modelsOf(conf).filter((m) => m.agent === agent));
	const off = $derived(offModels(conf));
	const offHere = $derived(mine.filter((m) => off.includes(m.value)).map((m) => m.value));
	const on = $derived(mine.length - offHere.length);

	const bases = $derived.by(() => {
		const out = new Map<string, Map<string, Model>>();
		for (const m of mine) {
			const { base, effort } = split(m.value);
			out.set(base, (out.get(base) ?? new Map()).set(effort, m));
		}
		return [...out];
	});
	const cols = $derived(EFFORTS.filter(([e]) => e !== 'max' || mine.some((m) => split(m.value).effort === 'max')));
	const isOn = (m: Model | undefined) => m && !off.includes(m.value);
	const sub = (base: string, all: Map<string, Model>) =>
		[...usesOf(conf, (n) => split(n).base === base), [...all.values()].some((m) => m.priced) ? '' : 'no price'].filter(Boolean).join(', ').replace(/^no/, 'No');
	const levels = $derived(bases.filter(([, all]) => EFFORTS.some(([e]) => all.has(e))).map(([base, all]) => ({ key: base, label: baseName(base), sub: sub(base, all), cells: cols.map(([e]) => isOn(all.get(e))) })));
	// A name without an effort leaves it to the program.
	const plain = $derived(bases.filter(([, all]) => all.has('')).map(([base, all]) => ({ key: base, label: baseName(base), sub: [sub(base, all), 'no effort levels'].filter(Boolean).join(', ').replace(/^no/, 'No'), cells: [isOn(all.get(''))] })));
	let all = $state(false);
	const shown = $derived(few && !all ? levels.slice(0, few) : levels);
	const hidden = $derived(levels.length - shown.length);

	let busy = $state('');
	const store = async (disabled: string[]) => {
		await post('/config/models', { disabled });
		await reload();
	};
	async function toggle(name: string, base: string, to: boolean) {
		busy = base;
		if (!(await act(() => store(to ? off.filter((x) => x !== name) : [...off, name])))) await reload();
		busy = '';
	}

	let picked = $state<string[]>([]);
	const used = (m: Model) => usesOf(conf, (n) => n === m.value);
	const canGo = $derived(mine.filter((m) => !used(m).length));
	const offFree = $derived(canGo.filter((m) => offHere.includes(m.value)).map((m) => m.value));
	$effect(() => {
		if (removing) picked = [];
	});
	async function remove() {
		const r = await post<{ removed: string[]; kept: string[] }>('/config/model-remove', { models: picked });
		await reload();
		if (r.kept.length) throw new Error(`${plural(r.removed.length, 'model')} removed. ${r.kept.join('. ')}.`);
	}
</script>

{#if mine.length}
	<div class="grids">
		{#if shown.length}<TickGrid label="{agent} models" cols={cols.map(([, label]) => label)} rows={shown} {busy} ontoggle={(base, i, to) => void toggle(`${base}-${cols[i][0]}`, base, to)} />{/if}
		{#if plain.length && !hidden}<TickGrid label="{agent} models without effort levels" cols={['On']} rows={plain} {busy} ontoggle={(base, _, to) => void toggle(base, base, to)} />{/if}
		<div class="hrow">
			{#if hidden}<Btn onclick={() => void (all = true)}>Show {hidden + plain.length} more</Btn>{/if}
			{#if offHere.length}<Btn onclick={() => store(off.filter((x) => !offHere.includes(x)))}>Turn all on</Btn>{/if}
			{#if on}<Btn onclick={() => store([...new Set([...off, ...mine.map((m) => m.value)])])}>Turn all off</Btn>{/if}
			{#if !bare}<Btn onclick={() => void (removing = true)}>Remove…</Btn>{/if}
		</div>
	</div>
{:else}<Empty title="No {agent} models" text="Add one that the program on this server knows." />{/if}

<ModelAdd {agent} saved={reload} bind:open={adding} />

<FormSheet title="Remove {agent} models" ok="Remove" disabled={!picked.length} done="Removed." bind:open={removing} submit={remove}>
	<p class="sec">People can’t choose them for new sessions, and sessions that run on one keep it. You can add them again later. The next time a price is saved, theirs go too, and past work on a model without a price doesn’t count in Spend. To keep a price, turn the model off instead.</p>
	{#if offFree.length}<div><Btn onclick={() => void (picked = offFree)}>Pick all that are off</Btn></div>{/if}
	<div>
		{#each mine as m (m.value)}
			{const by = $derived(used(m))}
			{#if by.length}<div class="used"><strong>{modelName(m.value)}</strong><span>Used by {by.join(', ')}. Choose another model there first.</span></div>
			{:else}<Toggle label={modelName(m.value)} help={offHere.includes(m.value) ? 'Off' : undefined} bind:checked={() => picked.includes(m.value), (to) => (picked = to ? [...picked, m.value] : picked.filter((x) => x !== m.value))} />{/if}
		{/each}
	</div>
</FormSheet>

<style>
	.grids {
		display: flex;
		flex-direction: column;
		gap: 12px;
		min-width: 0;
	}
	p {
		font-size: var(--sub);
	}
	.used {
		display: flex;
		flex-direction: column;
		justify-content: center;
		min-height: 44px;
		padding: 4px 0;
		color: var(--sec);
	}
	.used strong {
		font-weight: 500;
	}
	.used span {
		font-size: var(--sub);
	}
</style>
