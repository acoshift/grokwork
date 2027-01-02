import { plural } from '#lib/format.ts';
import { leadPR, shipWork, trackedWork, type Step, type Steps, type Work } from '#lib/slashes.ts';
import type { ActiveRun, PRFacts, ShipRow, TrackedPR } from '#lib/types.ts';
import { needWords } from './need.ts';

/** The slashes of a pull request from the facts that lists carry. What is not known
 * stays grey, and never counts as passed or as no. */
export function factsWork(f: PRFacts): Work {
	if (f.state === 'merged') return { steps: ['done', 'done', 'done', 'done'], text: 'Merged', tone: 'neutral' };
	if (f.state === 'closed') return { steps: ['done', '', '', ''], text: 'Closed', tone: 'neutral' };
	const checks: Step = f.checks === 'failed' ? 'stop' : f.checks === 'running' ? 'run' : f.checks === 'passed' ? 'done' : '';
	const read = f.need === 'review' || f.need === 'look';
	const review: Step = f.review === 'changes' || f.teamReview === 'changes_requested' ? 'stop' : f.review === 'waiting' || read ? 'wait' : f.review === 'approved' || f.teamReview === 'approved' ? 'done' : '';
	const steps = (last: Step = ''): Steps => ['done', checks, review, last];
	if (f.merging) return { steps: steps('run'), text: 'Merging', tone: 'active' };
	if (f.conflicts) return { steps: steps('stop'), text: 'Conflicts', tone: 'bad' };
	if (checks === 'stop') return { steps: steps(), text: f.checksFailed ? `${plural(f.checksFailed, 'check')} failed` : 'Checks failed', tone: 'bad' };
	if (review === 'stop') return { steps: steps(), text: 'Changes asked', tone: 'bad' };
	if (f.state === 'draft') return { steps: steps(), text: 'Draft', tone: 'neutral' };
	if (checks === 'run') return { steps: steps(), text: 'Checks are running', tone: 'active' };
	const found = f.findings ? plural(f.findings, 'finding') : '';
	if (f.ready) {
		if (read) return { steps: steps('ok'), text: [f.need === 'review' ? 'Read it first' : needWords(f.need)?.short, found].filter(Boolean).join(', '), tone: 'warning' };
		return { steps: steps('ok'), text: found ? `Ready, ${found}` : 'Ready', tone: 'good' };
	}
	if (review === 'wait') return { steps: steps(), text: 'Needs a review', tone: 'warning' };
	return { steps: steps(), text: 'Open', tone: 'neutral' };
}

/** A row of the ship board. Only the row knows that an agent works on it, and how far a
 * merge is. */
export function rowWork(r: ShipRow): Work {
	const w = shipWork(r);
	if (!r.facts || /^(merged|closed)$/.test(r.facts.state)) return r.facts ? factsWork(r.facts) : w;
	const f = factsWork(r.facts);
	if (r.facts.merging) return { ...f, text: w.tone === 'active' ? w.text : f.text };
	if (r.running || r.queue) return { steps: ['run', f.steps[1], f.steps[2], ''], text: 'Agent is working', tone: 'active' };
	return f;
}

/** The pull request that says most about a case, with what it is waiting for. */
export function fixWork(prs: TrackedPR[] | undefined): { pr: TrackedPR; work: Work } | undefined {
	const pr = leadPR(prs);
	return pr && { pr, work: pr.facts ? factsWork(pr.facts) : trackedWork(pr) };
}

/** A run on a session: its first slash moves, and the rest is how far its pull request is. */
export function runningWork(r: ActiveRun): Work {
	const fix = fixWork(r.prs)?.work;
	return { steps: fix && !/^(Merged|Closed)$/.test(fix.text) ? ['run', fix.steps[1], fix.steps[2], ''] : ['run', '', '', ''], text: r.activity || 'Running', tone: 'active' };
}
