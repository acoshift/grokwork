import { label } from '#lib/format.ts';
import { stepTone, trackedWork, type Step, type Steps, type Work } from '#lib/slashes.ts';
import type { PRFacts, TrackedPR } from '#lib/types.ts';

const CHECKS = new Map<string | undefined, Step>([['passed', 'done'], ['failed', 'stop'], ['running', 'run']]);
const REVIEW = new Map<string | undefined, Step>([['approved', 'done'], ['changes', 'stop'], ['waiting', 'wait']]);

/** How far a pull request is, from the facts beside it. What they leave out is not known, and
 * then the step is empty and nothing is said about it. */
function work(f: PRFacts): Work {
	if (f.state === 'merged') return { steps: ['done', 'done', 'done', 'done'], text: 'Merged', tone: 'neutral' };
	if (f.state === 'closed') return { steps: ['done', '', '', ''], text: 'Closed', tone: 'neutral' };
	const checks = CHECKS.get(f.checks) ?? '';
	const review = REVIEW.get(f.review) ?? '';
	const merge: Step = f.merging ? 'run' : f.conflicts ? 'stop' : f.ready ? 'ok' : '';
	const steps: Steps = ['done', checks, review, merge];
	const [text, step]: [string, Step] = f.merging ? ['Merging', 'run']
		: checks === 'stop' ? ['Checks failed', 'stop']
		: f.conflicts ? ['Conflicts', 'stop']
		: review === 'stop' ? ['Changes asked for', 'stop']
		: checks === 'run' ? ['Waiting for checks', 'run']
		: f.ready ? ['Ready', 'ok']
		: f.state === 'draft' ? ['Draft', '']
		: review === 'wait' ? ['Waits for review', 'wait']
		: [label(f.status || 'open'), ''];
	return { steps, text, tone: stepTone(step) };
}

export const prWork = (pr: TrackedPR): Work => (pr.facts ? work(pr.facts) : trackedWork(pr));
/** "webapp 128" */
export const prName = (pr: TrackedPR) => [pr.repo, pr.number].filter(Boolean).join(' ');
