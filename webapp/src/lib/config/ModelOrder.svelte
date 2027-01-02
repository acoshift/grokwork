<script lang="ts">
	import { Icon, Menu, Row, type MenuItem } from '#lib/ui/index.ts';
	import { autoOf, modelName, planOf, type Groups } from './models';
	import type { Conf } from './schema';

	// Models in the order they are tried.
	interface Props {
		label: string;
		value: string[];
		conf: Conf;
		models: Groups;
		/** What an empty list means. */
		unset?: string;
		/** Auto passes over plans, and backups do not. */
		auto?: boolean;
		onchange: (v: string[]) => void;
	}
	let { label, value, conf, models, unset, auto, onchange }: Props = $props();

	const limit = $derived(auto ? autoOf(conf).maxUsedPercent : undefined);
	const left = $derived(models.map((g) => ({ ...g, options: g.options.filter((o) => !value.includes(o.value)) })).filter((g) => g.options.length));
	function move(i: number, by: number) {
		const next = [...value];
		[next[i], next[i + by]] = [next[i + by], next[i]];
		onchange(next);
	}
	const menu = (i: number): MenuItem[] => [
		...(i > 0 ? [{ label: 'Move up', onclick: () => move(i, -1) }] : []),
		...(i < value.length - 1 ? [{ label: 'Move down', onclick: () => move(i, 1) }] : []),
		{ label: 'Remove', danger: true, onclick: () => onchange(value.filter((_, x) => x !== i)) }
	];
</script>

<div role="group" aria-label={label}>
	{#each value as name, i (name)}
		{const plan = $derived(planOf(conf, name, limit))}
		<div class="one">
			<span class="n" aria-hidden="true">{i + 1}</span>
			<Row title={modelName(name)} status={plan.tone === 'neutral' ? undefined : plan.text} tone={plan.tone} sub={plan.tone === 'neutral' ? plan.text : undefined}>
				{#snippet end()}<span class="quiet"><Menu items={menu(i)} label="Change {modelName(name)}" /></span>{/snippet}
			</Row>
		</div>
	{:else}{#if unset}<p>{unset}</p>{/if}{/each}
	{#if left.length}
		<label class="add-model">
			<Icon name="plus" size={15} weight={2.2} /><span>Add a model</span>
			<select
				aria-label="Add a model to {label}"
				value=""
				onchange={(ev) => {
					const picked = ev.currentTarget.value;
					ev.currentTarget.value = '';
					if (picked) onchange([...value, picked]);
				}}
			>
				<option value="">Choose a model</option>
				{#each left as g (g.group)}<optgroup label={g.group}>{#each g.options as o (o.value)}<option value={o.value}>{o.label}</option>{/each}</optgroup>{/each}
			</select>
		</label>
	{/if}
</div>

<style>
	.one {
		display: flex;
		align-items: flex-start;
		gap: 12px;
		margin-right: calc(-1 * var(--bleed));
	}
	.one > :global(.row) {
		flex: 1;
		min-width: 0;
	}
	.one + .one > :global(.row) {
		border-top: 1px solid var(--line);
	}
	.n {
		min-width: 10px;
		padding-top: 12px;
		line-height: 22px;
		color: var(--sec);
	}
	:global([data-ui='mac']) .n {
		padding-top: 10px;
		line-height: 20px;
	}
	/* On the page and not over it, so no glass. */
	.quiet :global(.act) {
		background: none;
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
		box-shadow: none;
		color: var(--sec);
	}
	p {
		padding: 4px 0;
		line-height: 22px;
	}
	.add-model {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 7px;
		height: 44px;
		margin-top: 8px;
		padding: 0 18px 0 15px;
		border-radius: 22px;
		background: var(--fill);
		font-size: 15px;
		font-weight: 600;
	}
	.add-model:focus-within {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
	}
	select {
		position: absolute;
		inset: 0;
		width: 100%;
		opacity: 0;
		font-size: 16px;
		cursor: pointer;
	}
	:global([data-ui='mac']) .add-model {
		height: 30px;
		padding: 0 13px 0 11px;
		font-size: 14px;
	}
</style>
