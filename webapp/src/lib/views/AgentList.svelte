<script lang="ts">
	import { path } from '#lib/api.ts';
	import { ago, plain } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActiveRun, AgentChatRow, ProjectName } from '#lib/types.ts';
	import { Row, Section } from '#lib/ui/index.ts';

	// The viewer's own chat with the agent of each project, on the phone's first page.
	let { projects, runs = [] }: { projects: ProjectName[]; runs?: ActiveRun[] } = $props();
	const chats = new Resource<{ chats: AgentChatRow[] }>(() => '/agent-chats', { live: ['history'] });

	const rows = $derived(
		projects
			.map((p) => ({
				p,
				chat: chats.data?.chats.find((c) => c.project === p.name),
				/** The viewer's own chat at work. Other people's are not sent. */
				busy: runs.find((r) => r.project === p.name && r.sessionKind === 'project_agent')
			}))
			// The latest conversation first, then the projects without one as they come.
			.toSorted((a, b) => (b.chat?.at ?? '').localeCompare(a.chat?.at ?? ''))
	);
	function said(c: AgentChatRow | undefined) {
		if (!c?.at) return chats.data ? 'No messages yet' : '';
		return plain(c.text) || (c.status === 'cancelled' ? 'Stopped.' : c.status === 'error' ? 'The last turn failed.' : '');
	}
</script>

<Section title="Agents">
	{#each rows as { p, chat, busy } (p.name)}
		<Row href={to(path('projects', p.name, 'agent'))} title={p.name} trail={chat?.at && !busy ? ago(chat.at, true) : undefined} status={busy ? busy.activity || 'Working' : undefined} tone="active" sub={busy ? undefined : said(chat) || ' '} clamp />
	{/each}
</Section>
