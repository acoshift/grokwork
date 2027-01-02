<script lang="ts">
	import { path } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import type { ClickUpTask, LinearIssue } from '#lib/types.ts';
	import { Btn, Markdown, Menu, Page, Section, Sheet, State, Status, type MenuItem } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Dispatch from './Dispatch.svelte';
	import { issueState } from './issue.ts';
	import RecordHead from './RecordHead.svelte';
	// A Linear issue or a ClickUp task. On its own page it draws the page too, and in a
	// pane only what is in it.
	let { project, kind, id, pane }: { project: string; kind: 'linear' | 'clickup'; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, kind, id));
	const one = new Resource<Partial<LinearIssue & ClickUpTask>>(() => at, { live: ['history'] });
	const where = $derived(kind === 'linear' ? 'Linear' : 'ClickUp');
	const key = $derived(one.data?.identifier || one.data?.customId || id);
	const canFix = $derived(me.canStartFix(project));
	let starting = $state(false);
	const menu = $derived<MenuItem[]>(one.data?.url ? [{ label: `Open in ${where}`, icon: 'external', href: one.data.url }] : []);
</script>

{#snippet fix()}{#if canFix && one.data}<Btn primary onclick={() => (starting = true)}>Fix it</Btn>{/if}{/snippet}

{#snippet body()}
	<State of={one}>
		{#snippet children(t)}
			{const now = $derived(issueState(t))}
			{const state = $derived(t.state || t.status)}
			<div class="record">
				<div class="stack">
					<RecordHead title={t.title || t.name || id} href={pane ? at : undefined}>
						{#snippet facts()}
							{#if pane}<span>{key}</span>{/if}
							<Status text={now.text} as={now.tone} />
							{#if t.workState && state}<span>{state} in {where}</span>{/if}
						{/snippet}
						{#if pane}{@render fix()}<Menu items={menu} label="More" />{/if}
					</RecordHead>
					<div class="record-grid">
						<div class="stack">
							<Section title="Description" padded>{#if t.description}<Markdown text={t.description} {project} />{:else}<p class="sec">No description.</p>{/if}</Section>
						</div>
						<div class="stack"><BoundSessions sessions={t.sessions} /></div>
					</div>
				</div>
			</div>
			<Sheet title="Fix {key}" bind:open={starting}>
				<Dispatch {project} heading="" hits={t.fixHits} actions={canFix ? [{ label: 'Start', icon: 'bolt', path: at + '/fix', primary: true }] : []} />
			</Sheet>
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	<Page title={one.data?.title || one.data?.name || key} subtitle={key} inline late back={path('projects', project, kind)}>
		{#snippet actions()}<Menu items={menu} label="More" />{/snippet}
		{#snippet main()}{@render fix()}{/snippet}
		{@render body()}
	</Page>
{/if}
