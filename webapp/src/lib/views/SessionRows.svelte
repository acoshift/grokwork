<script lang="ts">
	import { ago, title } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import type { SessionRow } from '#lib/types.ts';
	import { Row, Status } from '#lib/ui/index.ts';
	let { sessions, project }: { sessions: SessionRow[]; project?: string } = $props();
</script>

{#each sessions as s (s.sessionId)}
	<Row href={to(sessionPath(s.sessionId), { project })} title={title(s.goal, title(s.lastPrompt, s.sessionId))}>
		{#snippet meta()}
			<Status text={s.running ? 'running' : s.label} />
			{#if !project && s.project}<span>{s.project}</span>{/if}
			<span>{ago(s.updatedAt)}</span>
		{/snippet}
	</Row>
{/each}
