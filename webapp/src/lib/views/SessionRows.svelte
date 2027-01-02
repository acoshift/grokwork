<script lang="ts">
	import { ago, person, refName, title } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { leadPR, sessionWork } from '#lib/slashes.ts';
	import type { SessionRow } from '#lib/types.ts';
	import { WorkRow } from '#lib/ui/index.ts';
	let { sessions, project }: { sessions: SessionRow[]; project?: string } = $props();
	function where(s: SessionRow) {
		const pr = leadPR(s.prs);
		return pr?.number ? refName(pr.repo || s.project, pr.number) : project ? undefined : s.project;
	}
</script>

{#each sessions as s (s.sessionId)}
	<WorkRow href={to(sessionPath(s.sessionId, project))} title={title(s.goal, title(s.lastPrompt, s.sessionId))} work={sessionWork(s)} where={where(s)} who={person(s.ownerName || s.lastUser)} when={ago(s.updatedAt, true)} />
{/each}
