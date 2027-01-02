// The four slashes of a piece of work: Code, Checks, Review, Merge. This is the one
// place that works them out, for lists and for the track on a record's page.
// What is not known is '' (not started), and never counts as passed. The server says it in
// `facts`; rows of an older server have none, and then their own fields are read.
import { label, plural, type Tone } from './format';
import type { ActiveRun, CaseDetail, MergeJob, PRDetail, PRFacts, ScheduleRun, SearchHit, SessionRow, ShipRow, TodayItem, TrackedPR } from './types';
import { needWords } from './views/need';

/** '' not started or not known, done, run under way, ok ready to go, wait needs somebody,
 * stop is in the way. */
export type Step = '' | 'done' | 'run' | 'ok' | 'wait' | 'stop';
export type Steps = [Step, Step, Step, Step];

/** What a row says about a piece of work: the slashes, and the one status that matters
 * most now. */
export interface Work {
	steps: Steps;
	text: string;
	tone: Tone;
}

export interface TrackStep {
	name: string;
	state: Step;
	note?: string;
}

export const WORK_STEPS = ['Code', 'Checks', 'Review', 'Merge'];
export const CASE_STEPS = ['Intake', 'Investigate', 'Answer', 'Closed'];

const WORDS: Record<Step, string> = { '': 'not started', done: 'done', run: 'under way', ok: 'ready', wait: 'waits for somebody', stop: 'in the way' };
/** For a screen reader. */
export const say = (steps: Step[], names = WORK_STEPS) => steps.map((s, i) => `${names[i]} ${WORDS[s]}`).join(', ');

const TONES: Record<Step, Tone> = { '': 'neutral', done: 'neutral', run: 'active', ok: 'good', wait: 'warning', stop: 'bad' };
export const stepTone = (s: Step) => TONES[s];

const upper = (s: string | undefined) => (s ?? '').toUpperCase();
const conflicts = (state: string | undefined) => /^(DIRTY|CONFLICTING)$/.test(upper(state));

/** Whether a merge that was asked for is still under way. */
export const merging = (job: MergeJob | undefined) => !!job && job.active !== false && !/^(merged|merge failed)$/i.test(job.phase ?? '');

/** The server's summary of GitHub's checks in numbers. Only for rows without facts, and
 * never for showing: the summary itself is written in signs. */
export function checkCounts(raw: string | undefined) {
	const n = (sign: string) => Number(new RegExp(sign + '\\s*(\\d+)').exec(raw ?? '')?.[1] ?? 0);
	return { passed: n('✓'), failed: n('✗'), running: n('…'), none: raw?.trim().toLowerCase() === 'none' };
}

/** The checks on GitHub of a pull request's page, in numbers. */
export function prCounts(d: Pick<PRDetail, 'checks' | 'checkRuns'>) {
	if (!d.checkRuns?.length) return checkCounts(d.checks);
	const n = (result: string) => d.checkRuns!.filter((c) => c.result === result).length;
	return { passed: n('pass'), failed: n('fail'), running: n('pending'), none: n('skipping') === d.checkRuns.length };
}

type Counts = Omit<ReturnType<typeof checkCounts>, 'none'>;
const countFacts = (c: Counts) => ({ checksPassed: c.passed, checksFailed: c.failed, checksRunning: c.running });
function countState(c: ReturnType<typeof checkCounts>, failing = false): PRFacts['checks'] {
	return c.failed || failing ? 'failed' : c.running ? 'running' : c.passed ? 'passed' : c.none ? 'none' : undefined;
}

type Known = Partial<PRFacts>;

/** What an older answer of the server says, in the words of facts. */
function rowFacts(r: ShipRow): Known {
	const counts = checkCounts(r.checks);
	const review = upper(r.review);
	return {
		state: (r.isDraft ? 'draft' : (r.state ?? 'open').toLowerCase()) as PRFacts['state'],
		ready: r.ready,
		checks: countState(counts, r.checksFailing),
		...countFacts(counts),
		review: review === 'CHANGES_REQUESTED' ? 'changes' : review === 'REVIEW_REQUIRED' ? 'waiting' : review === 'APPROVED' ? 'approved' : undefined,
		teamReview: r.teamRollup,
		conflicts: conflicts(r.mergeState),
		merging: merging(r.mergeJob),
		findings: r.quickReview?.findings,
		need: r.quickReview?.need
	};
}

function prFacts(pr: TrackedPR): Known {
	if (pr.facts) return pr.facts;
	return { state: (pr.isDraft && !/^(merged|closed)$/i.test(pr.state ?? '') ? 'draft' : (pr.state || 'open').toLowerCase()) as PRFacts['state'], checks: pr.failing ? 'failed' : undefined };
}

function checksStep(f: Known): { state: Step; note: string } {
	const { checksPassed: ok = 0, checksFailed: bad = 0, checksRunning: busy = 0 } = f;
	switch (f.checks) {
		case 'failed':
			return { state: 'stop', note: bad ? `${bad} of ${ok + bad + busy} failed` : 'Failed' };
		case 'running':
			return { state: 'run', note: ok && busy ? `${ok} of ${ok + busy} done` : 'Running' };
		case 'passed':
			return { state: 'done', note: ok ? `${ok} passed` : 'Passed' };
		case 'none':
			return { state: '', note: 'None' };
	}
	return { state: '', note: 'Not known yet' };
}

function reviewStep(f: Known): Step {
	if (f.review === 'changes' || f.teamReview === 'changes_requested') return 'stop';
	if (f.review === 'waiting' || f.need === 'review' || f.need === 'look') return 'wait';
	if (f.review === 'approved' || f.teamReview === 'approved') return 'done';
	return '';
}

const failedText = (f: Known) => (f.checksFailed ? plural(f.checksFailed, 'check') + ' failed' : 'Checks failed');

/** An open or ended pull request by its facts. Every list goes through this. */
export function factsWork(f: Known): Work {
	if (f.state === 'merged') return { steps: ['done', 'done', 'done', 'done'], text: 'Merged', tone: 'neutral' };
	if (f.state === 'closed') return { steps: ['done', '', '', ''], text: 'Closed', tone: 'neutral' };
	const checks = checksStep(f).state;
	const review = reviewStep(f);
	const at = (merge: Step): Steps => ['done', checks, review, merge];
	if (f.merging) return { steps: at('run'), text: 'Merging', tone: 'active' };
	if (f.conflicts) return { steps: at('stop'), text: 'Conflicts', tone: 'bad' };
	if (checks === 'stop') return { steps: at(''), text: failedText(f), tone: 'bad' };
	if (review === 'stop') return { steps: at(''), text: 'Changes asked', tone: 'bad' };
	if (f.state === 'draft') return { steps: at(''), text: 'Draft', tone: 'neutral' };
	if (checks === 'run') return { steps: at(''), text: 'Checks are running', tone: 'active' };
	if (f.ready) {
		const found = f.findings ? plural(f.findings, 'finding') : '';
		const read = f.need === 'review' ? 'Read it first' : f.need === 'look' ? needWords('look')!.short : '';
		if (read) return { steps: at('ok'), text: [read, found].filter(Boolean).join(', '), tone: 'warning' };
		return { steps: at('ok'), text: found ? `Ready, ${found}` : 'Ready', tone: 'good' };
	}
	if (review === 'wait') return { steps: at(''), text: 'Needs a review', tone: 'warning' };
	return { steps: at(''), text: 'Open', tone: 'neutral' };
}

const over = (f: Known) => f.state === 'merged' || f.state === 'closed';

/** The slashes while an agent works on it: what was checked and read is what it was. */
function busySteps(f: Known | undefined): Steps {
	if (!f || over(f)) return ['run', '', '', ''];
	const [, checks, review] = factsWork(f).steps;
	return ['run', checks === 'run' ? '' : checks, review, ''];
}

/** A row of the ship board or of Today. */
export function shipWork(r: ShipRow): Work {
	const f = r.facts ?? rowFacts(r);
	const work = factsWork(f);
	if (over(f)) return work;
	// The job says which part of the merge it is at.
	if (f.merging) return { ...work, text: label(r.mergeJob?.phase || 'Merging') };
	if (r.running || r.queue) return { steps: busySteps(f), text: 'Agent is working', tone: 'active' };
	return work;
}

/** A pull request on a session, a case, or anything else that only names it. */
export const trackedWork = (pr: TrackedPR): Work => factsWork(prFacts(pr));

/** The pull request that says most about a session: one that is open before one that ended. */
export const leadPR = (prs: TrackedPR[] | undefined) => prs?.find((p) => !over(prFacts(p))) ?? prs?.at(-1);

/** A session. activity is what its run does now, where that is known. */
export function sessionWork(s: Pick<SessionRow, 'running' | 'label' | 'prs' | 'openQuestionCount' | 'shippedAt'>, activity?: string): Work {
	const pr = leadPR(s.prs);
	const f = pr && prFacts(pr);
	if (s.running) return { steps: busySteps(f), text: activity || 'Running', tone: 'active' };
	if (pr && f) {
		const work = factsWork(f);
		if (over(f)) return work;
		if (s.label === 'blocked') return { ...work, ...labelWork(s.label) };
		if (s.openQuestionCount) return { ...work, ...asks };
		// The session's own label says more than that the pull request is open.
		if (work.text === 'Open' && s.label && (!pr.facts || LABELS.has(s.label))) return { ...work, ...labelWork(s.label) };
		return work;
	}
	// It went to the main branch by itself. Nothing here says that it was checked or read.
	if (s.shippedAt) return { steps: ['done', '', '', 'done'], text: 'Shipped', tone: 'neutral' };
	if (s.openQuestionCount && s.label !== 'blocked') return { steps: ['', '', '', ''], ...asks };
	return { steps: ['', '', '', ''], ...labelWork(s.label) };
}

const asks = { text: 'Needs an answer', tone: 'warning' as Tone };
const LABELS = new Map<string, { text: string; tone: Tone }>([
	['needs_review', { text: 'Needs review', tone: 'warning' }],
	['blocked', { text: 'Blocked', tone: 'bad' }]
]);
function labelWork(raw: string | undefined): { text: string; tone: Tone } {
	return LABELS.get(raw ?? '') ?? { text: label(raw), tone: 'neutral' };
}

export const runWork = (r: ActiveRun): Work => {
	const pr = leadPR(r.prs);
	return { steps: busySteps(pr && prFacts(pr)), text: r.activity || 'Running', tone: 'active' };
};

/** The case of a session by its key, with its title where the session has another one. */
export const caseName = (s: { caseKey?: string; caseTitle?: string; goal?: string }) => [s.caseKey, s.goal && s.caseTitle !== s.goal ? s.caseTitle : ''].filter(Boolean).join(' ');

/** One time that a schedule ran, by the session that it started. */
export function scheduleWork(r: ScheduleRun): Work {
	if (r.error) return { steps: ['', '', '', ''], text: 'Did not start', tone: 'bad' };
	if (r.skipped) return { steps: ['', '', '', ''], text: 'Skipped', tone: 'neutral' };
	return sessionWork(r);
}

/** A search hit with a pull request. The others have no slashes. */
export function hitWork(h: SearchHit): Work | undefined {
	const pr = leadPR(h.prs);
	return pr && trackedWork(pr);
}

/** Something that waits for the viewer: why it does, and how far its pull request is. */
export function todayWork(i: TodayItem): Work {
	const why = i.reasons ?? [];
	const steps: Steps = i.facts ? factsWork(i.facts).steps : [i.prNumber ? 'done' : '', why.includes('ci') ? 'stop' : '', why.includes('review') ? 'wait' : '', ''];
	if (why.includes('ci')) return { steps, text: failedText(i.facts ?? {}), tone: 'bad' };
	if (why.includes('sla')) return { steps, text: 'Answer is late', tone: 'bad' };
	if (why.includes('review')) return { steps, text: 'Your review is asked for', tone: 'warning' };
	if (why.includes('decision')) return { steps, text: 'Waits for your answer', tone: 'warning' };
	return { steps, text: label(why[0] ?? i.kind), tone: 'warning' };
}

/** The track on a pull request's page. */
export function prTrack(d: PRDetail): TrackStep[] {
	const files = d.changedFiles ? plural(d.changedFiles, 'file') : '';
	const state = upper(d.state);
	if (state === 'MERGED') return WORK_STEPS.map((name, i) => ({ name, state: 'done', note: ['' + files, '', '', 'Merged'][i] }));
	const counts = prCounts(d);
	const known = checksStep({ checks: countState(counts), ...countFacts(counts) });
	// One that somebody stopped has no result, so the others do not make it passed.
	const stopped = d.checkRuns?.filter((c) => c.result === 'cancel').length ?? 0;
	const gh = stopped && !counts.failed && !counts.running ? { state: '' as Step, note: `${stopped} stopped` } : known;
	const mine = d.serverChecks?.old ? '' : upper(d.serverChecks?.run?.status);
	// The checks on this server count too. GitHub may not have heard of them.
	const checks: { state: Step; note: string } =
		gh.state === 'stop' ? gh
		: mine === 'FAILED' ? { state: 'stop', note: 'Failed' }
		: mine === 'RUNNING' || mine === 'QUEUED' ? { state: 'run', note: 'Running' }
		: gh.state === '' && !stopped && mine === 'PASSED' ? { state: 'done', note: 'Passed' }
		: gh.state === 'done' && mine === 'CANCELLED' ? { state: '', note: 'Stopped' }
		: gh;
	const review = upper(d.reviewDecision);
	const third: { state: Step; note: string } =
		review === 'CHANGES_REQUESTED' || d.teamRollup === 'changes_requested' ? { state: 'stop', note: 'Changes asked' }
		: review === 'REVIEW_REQUIRED' ? { state: 'wait', note: 'Needed' }
		: d.quickReview?.need === 'review' && !d.quickReview.old ? { state: 'wait', note: 'Read it first' }
		: d.quickReview?.need === 'look' && !d.quickReview.old ? { state: 'wait', note: 'Take a look' }
		: review === 'APPROVED' || d.teamRollup === 'approved' ? { state: 'done', note: review === 'APPROVED' ? 'Approved' : 'Team approved' }
		: { state: '', note: 'Not yet' };
	const ready = state === 'OPEN' && !d.isDraft && /^(CLEAN|BEHIND|MERGEABLE)$/.test(upper(d.mergeStateStatus)) && checks.state !== 'stop' && checks.state !== 'run' && (known.state === 'done' || checks.state === 'done' || counts.none || stopped > 0) && third.state !== 'stop' && review !== 'REVIEW_REQUIRED';
	const last: { state: Step; note: string } =
		state === 'CLOSED' ? { state: '', note: 'Closed' }
		: merging(d.mergeJob) ? { state: 'run', note: label(d.mergeJob!.phase || 'Merging') }
		: conflicts(d.mergeStateStatus) || conflicts(d.mergeable) ? { state: 'stop', note: 'Conflicts' }
		: d.isDraft ? { state: '', note: 'Draft' }
		: ready ? { state: 'ok', note: 'Ready' }
		: { state: '', note: 'Not yet' };
	return [{ name: 'Code', state: 'done', note: files }, { name: 'Checks', ...checks }, { name: 'Review', ...third }, { name: 'Merge', ...last }];
}

/** The track on a case. */
export function caseTrack(c: Pick<CaseDetail, 'phase' | 'running' | 'closed' | 'needsEngineer'>): TrackStep[] {
	const at = (c.phase ?? '').toLowerCase();
	const done = c.closed || at === 'closed';
	const n = done ? 4 : at === 'answered' ? 3 : /investigate|fixing|shipping/.test(at) ? 1 : 0;
	return CASE_STEPS.map((name, i): TrackStep => {
		if (i < n) return { name, state: 'done' };
		if (i > n) return { name, state: '' };
		if (i === 0) return { name, state: c.running ? 'run' : 'wait', note: c.running ? 'Agent is on it' : 'New' };
		if (i === 1) {
			if (c.needsEngineer) return { name, state: 'wait', note: 'Needs an engineer' };
			return { name, state: 'run', note: at === 'investigate' ? (c.running ? 'Agent is on it' : 'Under way') : 'Being fixed' };
		}
		return { name, state: '', note: i === 3 ? 'Waits for the customer' : '' };
	});
}
