<script lang="ts">
	import type { Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import { param, to } from '#lib/nav.ts';
	import type { Resource } from '#lib/query.svelte.ts';
	import { Icon, Page, Row, Section, State } from '#lib/ui/index.ts';
	import ConfigForm from './ConfigForm.svelte';
	import type { Conf, Pane } from './schema';

	interface Props {
		title: string;
		subtitle?: string;
		base: string;
		back: string;
		panes: Pane[];
		of: Resource<Conf>;
		/** The settings inside the server's answer. */
		pick?: (c: Conf) => Conf | undefined;
		project?: string;
		models?: { group: string; options: { value: string; label: string }[] }[];
		/** Shown above the pane's forms. */
		lead?: Snippet<[string, Conf]>;
		extra: Snippet<[string, Conf]>;
	}
	let { title, subtitle, base, back, panes, of, pick = (c) => c, project, models, lead, extra }: Props = $props();
	const asked = $derived(panes.find((p) => p.id === param('pane')));
	const pane = $derived(asked ?? (device.phone ? undefined : panes[0]));
</script>

<Page
	title={device.phone && pane ? pane.title : title}
	subtitle={device.phone && pane ? title : subtitle}
	inline={device.phone && !!pane}
	back={device.phone ? (pane ? base : back) : undefined}
>
	{#if !pane}
		<Section>{#each panes as p (p.id)}<Row icon={p.icon} title={p.title} href={to(base, { pane: p.id })} />{/each}</Section>
	{:else}
		<div class="cols">
			{#if !device.phone}
				<nav aria-label={title}>
					{#each panes as p (p.id)}
						<a href={to(base, { pane: p.id })} aria-current={p === pane ? 'page' : undefined}><Icon name={p.icon} size={17} weight={1.7} />{p.title}</a>
					{/each}
				</nav>
			{/if}
			<div class="body">
				<State {of}>
					{#snippet children(data)}
						{const conf = $derived(pick(data))}
						{#if conf}
							{#key pane.id}
								{@render lead?.(pane.id, conf)}
								{#each pane.forms.filter((f) => !f.when || f.when(conf)) as form (form.action)}<ConfigForm {form} {conf} {project} {models} saved={() => of.reload()} />{/each}
								{@render extra(pane.id, conf)}
							{/key}
						{:else}<p class="sec">These settings are not available to you.</p>{/if}
					{/snippet}
				</State>
			</div>
		</div>
	{/if}
</Page>

<style>
	.cols {
		display: flex;
		align-items: flex-start;
		gap: 24px;
	}
	nav {
		position: sticky;
		top: 0;
		flex: 0 0 196px;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}
	a {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 40px;
		padding: 4px 12px;
		border-radius: 10px;
		text-decoration: none;
	}
	a[aria-current] {
		background: var(--sel);
		font-weight: 600;
	}
	.body {
		flex: 1;
		min-width: 0;
		max-width: 640px;
		display: flex;
		flex-direction: column;
		gap: 24px;
	}
	:global([data-ui='mac']) nav {
		flex-basis: 170px;
	}
	:global([data-ui='mac']) a {
		min-height: 28px;
		padding: 2px 8px;
		border-radius: 6px;
	}
	@media (hover: hover) {
		a:not([aria-current]):hover {
			background: var(--fill);
		}
	}
</style>
