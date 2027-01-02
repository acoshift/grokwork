<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { param } from '#lib/nav.ts';
	import { Empty, Field, FormSheet, Row, Section, Status, Btn } from '#lib/ui/index.ts';
	import { AGENTS, baseName, split } from './models';
	import type { Conf } from './schema';

	let { conf, reload }: { conf: Conf; reload: () => Promise<unknown> } = $props();

	const RATE = [
		['Input', 'inputPerMTok', 'Input'],
		['Output', 'outputPerMTok', 'Output'],
		['CacheRead', 'cacheReadPerMTok', 'Cache read'],
		['CacheWrite', 'cacheWritePerMTok', 'Cache write']
	] as const;
	type Kind = (typeof RATE)[number][0];
	type Rate = Record<Kind, string> & { Model: string; Agent: string; Uses?: string[] | null };

	const rates = $derived((conf.modelRateItems as Rate[] | null | undefined) ?? []);
	const missing = (r: Rate) => RATE.filter(([k]) => !r[k]).map(([, , label]) => label.toLowerCase());
	const shown = $derived(param('without') ? rates.filter((r) => missing(r).length) : rates);
	const others = $derived([...new Set(rates.map((r) => r.Agent))].filter((a) => !AGENTS.includes(a)));
	const words = (r: Rate) => [r.Input && `in ${r.Input}`, r.Output && `out ${r.Output}`, r.CacheRead && r.CacheWrite ? `cache ${r.CacheRead} and ${r.CacheWrite}` : r.CacheRead ? `cache read ${r.CacheRead}` : r.CacheWrite && `cache write ${r.CacheWrite}`].filter(Boolean).join(', ').replace(/^./, (x) => x.toUpperCase());
	const uses = (r: Rate) => r.Uses?.join(', ');
	// Not there when it could not be read, and then nothing is said.
	const last = (r: Rate) =>
		Object.entries((conf.modelsUsed as Record<string, string> | undefined) ?? {})
			.filter(([n]) => split(n).base.toLowerCase() === r.Model)
			.map(([, at]) => at)
			.sort()
			.at(-1);

	let open = $state(false);
	let model = $state('');
	let typed = $state<Record<Kind, string>>({ Input: '', Output: '', CacheRead: '', CacheWrite: '' });
	function edit(r: Rate) {
		model = r.Model;
		typed = { Input: r.Input, Output: r.Output, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite };
		open = true;
	}
	// The server takes the whole table.
	async function save() {
		const out: Record<string, Record<string, number>> = {};
		for (const r of rates) {
			const from = r.Model === model ? typed : r;
			const row: Record<string, number> = {};
			for (const [k, key, label] of RATE) {
				const v = from[k].trim();
				if (!v) continue;
				if (!(Number(v) >= 0)) throw new Error(`${label} for ${baseName(r.Model)} must be a number.`);
				row[key] = Number(v);
			}
			if (Object.keys(row).length) out[r.Model] = row;
		}
		await post('/config/model-rates', { rates: out });
		await reload();
	}
</script>

{#each [...AGENTS, ...others] as a (a)}
	{const mine = $derived(shown.filter((r) => r.Agent === a))}
	{#if mine.length}
		<Section title={a || 'Other models'}>
			{#each mine as r (r.Model)}
				{const none = $derived(missing(r).length === RATE.length)}
				<Row title={baseName(r.Model)}>
					{#snippet meta()}
						{#if none}<Status text="No price" as="warning" />{:else}<span>{words(r)}</span>{#if missing(r).length}<Status text="No price for {missing(r).join(' and ')}" as="warning" />{/if}{/if}
						{#if none && uses(r)}<span>Used for {uses(r)}</span>{/if}{#if none && last(r)}<span>Last run {ago(last(r), true)}</span>{/if}
					{/snippet}
					{#snippet end()}<Btn label="{none ? 'Add' : 'Edit'} the price of {baseName(r.Model)}" onclick={() => edit(r)}>{none ? 'Add' : 'Edit'}</Btn>{/snippet}
				</Row>
			{/each}
		</Section>
	{/if}
{/each}
{#if !shown.length}<Empty title="Every model has a price" />{/if}

<FormSheet title={baseName(model)} ok="Save" done="Price saved." note="Dollars for a million tokens. An empty price is unknown, not free: work on this model is then left out of the total." bind:open submit={save}>
	<div class="two">{#each RATE as [k, , label] (k)}<Field {label} type="number" placeholder="Not known" bind:value={typed[k]} />{/each}</div>
</FormSheet>

<style>
	.two {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 14px 12px;
	}
</style>
