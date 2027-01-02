<script lang="ts">
	import type { Snippet } from 'svelte';
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import { device } from '#lib/device.svelte.ts';
	import { param, to } from '#lib/nav.ts';
	import type { Resource } from '#lib/query.svelte.ts';
	import { Btn, Page, Row, Section, State } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import ConfigForm from './ConfigForm.svelte';
	import { Editor } from './editor.svelte';
	import type { Groups } from './models';
	import type { Conf, FormSpec, Pane, Sum } from './schema';

	interface Props {
		title: string;
		subtitle: string;
		/** The title where the list of settings is beside the form. */
		wideTitle?: string;
		base: string;
		back: string;
		panes: Pane[];
		of: Resource<Conf>;
		/** The settings inside the server's answer. */
		pick?: (c: Conf) => Conf | undefined;
		project?: string;
		models?: Groups;
		/** Values for the list that are not in the settings themselves. */
		sums?: Record<string, Sum>;
		/** Older names of panes, which links still have. */
		moved?: Record<string, string>;
		/** Forms of a pane that depend on what is stored. */
		more?: (pane: string, c: Conf) => FormSpec[];
		/** Beside the page's title. */
		actions?: Snippet<[string, Conf, string]>;
		/** After the list on a phone. */
		below?: Snippet<[Conf]>;
		/** Above and under the pane's forms. */
		lead?: Snippet<[string, Conf, string]>;
		/** Under the form with this action. */
		under?: Snippet<[string, Conf]>;
		extra: Snippet<[string, Conf, string]>;
	}
	let { title, subtitle, wideTitle = title, base, back, panes, of, pick = (c) => c, project, models, sums = {}, moved = {}, more, actions, below, lead, under, extra }: Props = $props();

	const wanted = $derived(moved[param('pane')] ?? param('pane'));
	const pane = $derived(panes.find((p) => p.id === wanted) ?? (device.phone ? undefined : panes.find((p) => p.id === 'general')));
	const screen = $derived(pane?.screens?.find((s) => s.id === param('at')));
	const whole = $derived(device.phone || !!pane?.full);
	const conf = $derived(of.data && pick(of.data));
	const forms = $derived(conf && pane ? (screen?.forms ?? [...pane.forms.filter((f) => !f.when || f.when(conf)), ...(more?.(pane.id, conf) ?? [])]) : []);

	const editor = new Editor(() => ({ conf, forms, project, reload: of.reload }));

	// What was typed and not saved would be gone.
	beforeNavigate(async (nav) => {
		if (!editor.dirty) return;
		const url = nav.to?.url;
		if (url && url.pathname === page.url.pathname && url.searchParams.get('pane') === page.url.searchParams.get('pane') && url.searchParams.get('at') === page.url.searchParams.get('at')) return;
		nav.cancel();
		if (nav.type === 'leave' || !url) return; // the browser asks
		if (!(await dialogs.confirm({ title: 'Leave without saving?', message: 'What you changed here is not saved.', ok: 'Leave', danger: true }))) return;
		editor.undo();
		if (nav.type === 'popstate' && nav.delta) history.go(nav.delta);
		else if (nav.willUnload) location.href = url.href;
		else await goto(url);
	});

	const groups = $derived.by(() => {
		const out: { title?: string; panes: Pane[] }[] = [];
		for (const p of panes) {
			// The list of projects is under the settings themselves.
			if (below && p.id === 'projects') continue;
			if (out.at(-1)?.title !== p.group || !out.length) out.push({ title: p.group, panes: [] });
			out.at(-1)!.panes.push(p);
		}
		return out;
	});
	function sum(p: Pane): { text?: string; tone?: 'warning' } | Exclude<Sum, string> {
		const s = sums[p.id] ?? (conf && p.sum?.(conf));
		return typeof s === 'string' ? { text: s } : (s ?? {});
	}

	const head = $derived.by(() => {
		if (!pane) return { title, sub: subtitle, back };
		if (screen) return { title: screen.title, sub: screen.sub, back: to(base, { pane: pane.id }) };
		if (whole) return { title: pane.title, sub: pane.sub ?? (project || undefined), back: base };
		return { title: wideTitle, sub: undefined, back: undefined };
	});
</script>

{#snippet save()}
	{#if editor.dirty}<Btn disabled={editor.busy} onclick={editor.undo}>Undo</Btn>{/if}
	<Btn primary busy={editor.busy} disabled={!editor.dirty} done="Saved." onclick={editor.save}>Save changes</Btn>
{/snippet}
{#snippet tools()}{#if pane && conf}{@render actions?.(pane.id, conf, screen?.id ?? '')}{/if}{/snippet}

{#snippet content(p: Pane)}
	<State {of}>
		{#snippet children()}
			{#if conf}
				{const at = $derived(screen?.id ?? '')}
				{#key p.id + at}
					{@render lead?.(p.id, conf, at)}
					{#each forms as form (form.id ?? form.action)}<ConfigForm {form} {editor} {models} />{@render under?.(form.action, conf)}{/each}
					{@render extra(p.id, conf, at)}
				{/key}
			{:else}<p class="sec">These settings are not available to you.</p>{/if}
		{/snippet}
	</State>
{/snippet}

<Page title={head.title} subtitle={head.sub} back={head.back} actions={actions ? tools : undefined} main={forms.length ? save : undefined}>
	{#if !pane}
		{#if of.error && !of.data}<p class="bad">{of.error}</p>{/if}
		{#each groups as g, i (g.title ?? i)}
			<Section title={g.title}>
				{#each g.panes as p (p.id)}
					{const s = $derived(sum(p))}
					<Row title={p.title} status={s.tone && s.text} tone={s.tone} sub={s.tone ? undefined : s.text} href={to(base, { pane: p.id })} />
				{/each}
			</Section>
		{/each}
		{#if conf}{@render below?.(conf)}{/if}
	{:else if whole}
		<div class={['stack', { form: !!screen || device.phone }]}>{@render content(pane)}</div>
	{:else}
		<div class="cols">
			<nav aria-label={wideTitle}>
				{#each panes as p (p.id)}<a href={to(base, { pane: p.id })} aria-current={p === pane ? 'page' : undefined}>{p.title}</a>{/each}
			</nav>
			<div class="body">
				<div>
					<h2>{pane.title}</h2>
					{#if pane.sub}<p class="sec">{pane.sub}</p>{/if}
				</div>
				{@render content(pane)}
			</div>
		</div>
	{/if}
</Page>

<style>
	.bad {
		color: var(--stop);
	}
	.form {
		width: 100%;
		max-width: 640px;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) .form {
		--bleed: 0px;
	}
	.cols {
		display: flex;
		align-items: stretch;
		gap: 28px;
		/* Its lists end at the column, and not at the screen's edge. */
		--bleed: 0px;
	}
	nav {
		flex: 0 1 300px;
		min-width: 180px;
		display: flex;
		flex-direction: column;
	}
	a {
		display: flex;
		align-items: center;
		min-height: 44px;
		padding: 6px 16px;
		margin-left: -16px;
		border-radius: 22px;
		text-decoration: none;
	}
	a[aria-current] {
		background: var(--fill);
		font-weight: 600;
	}
	.body {
		flex: 2 1 480px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 26px;
		padding-left: 28px;
		border-left: 1px solid var(--line);
	}
	.body > :global(*) {
		max-width: 620px;
	}
	h2 {
		font-size: 22px;
		line-height: 28px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	:global([data-ui='mac']) a {
		min-height: 36px;
		padding: 4px 14px;
		margin-left: -14px;
		border-radius: 18px;
		font-size: 15px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 20px;
		line-height: 26px;
	}
	:global([data-ui='mac']) .body > div > p {
		font-size: 13px;
	}
	@media (hover: hover) {
		a:not([aria-current]):hover {
			background: var(--pick);
		}
	}
</style>
