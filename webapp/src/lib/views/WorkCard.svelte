<script lang="ts">
	import { person, title } from '#lib/format.ts';
	import { fromServer, prPath, sessionPath, to } from '#lib/nav.ts';
	import { sessionWork, trackedWork } from '#lib/slashes.ts';
	import type { SessionRow, TrackedPR } from '#lib/types.ts';
	import { Slashes, Status } from '#lib/ui/index.ts';
	// What a conversation made, at the end of it: a pull request or a session.
	let { pr, session }: { pr?: TrackedPR; session?: Pick<SessionRow, 'sessionId' | 'goal' | 'caseKey' | 'running' | 'label' | 'prs' | 'ownerName'> } = $props();
	const work = $derived(pr ? trackedWork(pr) : sessionWork(session!));
	const href = $derived(pr ? (pr.owner && pr.repo ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url)) : to(sessionPath(session!.sessionId)));
	const where = $derived(pr ? `${pr.repo ?? ''} ${pr.number}` : [session!.caseKey, ...(session!.prs ?? []).map((p) => `${p.repo ?? ''} ${p.number}`)].filter(Boolean).join(', ') || person(session!.ownerName));
</script>

<a href={href || undefined}>
	<span class="head"><span class="title">{pr ? pr.title || `Pull request ${pr.number}` : title(session!.goal, session!.caseKey || session!.sessionId)}</span><span class="steps"><Slashes steps={work.steps} /></span></span>
	<span class="sub facts"><span class="status"><Status text={work.text} as={work.tone} /></span><span>{where}</span></span>
</a>

<style>
	a {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 14px 16px;
		border: 1px solid var(--line);
		border-radius: 22px;
		text-decoration: none;
	}
	a:active {
		background: var(--fill);
	}
	.head {
		display: flex;
		justify-content: space-between;
		gap: 14px;
	}
	.steps {
		padding-top: 4px;
		line-height: 0;
	}
	.title {
		min-width: 0;
		line-height: 22px;
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.sub {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	@media (hover: hover) {
		a:hover .title {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
</style>
