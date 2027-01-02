// The four slashes of a piece of work: Code, Checks, Review, Merge. This is the one
// place that works them out, for lists and for the track on a record's page.
// What is not known is '' (not started), and never counts as passed.
import { label, plural, type Tone } from './format';
import type { ActiveRun, CaseDetail, MergeJob, PRDetail, SessionRow, ShipRow, TodayItem, TrackedPR } from './types';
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

/** GitHub's checks as the server writes them: "✓ 3 · ✗ 1 · … 2", "none", or nothing when
 * they have not been read. */
export function checkCounts(raw: string | undefined) {
	const n = (sign: string) => Number(new RegExp(sign + '\\s*(\\d+)').exec(raw ?? '')?.[1] ?? 0);
	return { passed: n('✓'), failed: n('✗'), running: n('…'), none: raw?.trim().toLowerCase() === 'none' };
}

function checksStep(raw: string | undefined, failing = false): { state: Step; note: string } {
	const c = checkCounts(raw);
	if (c.failed || failing) return { state: 'stop', note: c.failed ? `${c.failed} of ${c.passed + c.failed + c.running} failed` : 'Failed' };
	if (c.running) return { state: 'run', note: c.passed ? `${c.passed} of ${c.passed + c.running} done` : 'Running' };
	if (c.passed) return { state: 'done', note: `${c.passed} passed` };
	return { state: '', note: c.none ? 'None' : 'Not known yet' };
}

const upper = (s: string | undefined) => (s ?? '').toUpperCase();
const conflicts = (state: string | undefined) => /^(DIRTY|CONFLICTING)$/.test(upper(state));

function ended(state: string | undefined): Work | undefined {
	if (upper(state) === 'MERGED') return { steps: ['done', 'done', 'done', 'done'], text: 'Merged', tone: 'neutral' };
	if (upper(state) === 'CLOSED') return { steps: ['done', '', '', ''], text: 'Closed', tone: 'neutral' };
}

/** Whether a merge that was asked for is still under way. */
export const merging = (job: MergeJob | undefined) => !!job && job.active !== false && !/^(merged|merge failed)$/i.test(job.phase ?? '');

/** A row of the ship board or of Today. */
export function shipWork(r: ShipRow): Work {
	const over = ended(r.state);
	if (over) return over;
	const checks = checksStep(r.checks, r.checksFailing);
	const review = upper(r.review);
	const need = needWords(r.quickReview?.need);
	let third: Step = '';
	if (review === 'CHANGES_REQUESTED' || r.teamRollup === 'changes_requested') third = 'stop';
	else if (review === 'REVIEW_REQUIRED' || r.quickReview?.need === 'review' || r.quickReview?.need === 'look') third = 'wait';
	else if (review === 'APPROVED' || r.teamRollup === 'approved') third = 'done';
	const steps: Steps = ['done', checks.state, third, ''];

	if (merging(r.mergeJob)) return { steps: [...steps.slice(0, 3), 'run'] as Steps, text: label(r.mergeJob!.phase || 'Merging'), tone: 'active' };
	if (r.running || r.queue) return { steps: ['run', checks.state === 'run' ? '' : checks.state, third, ''], text: 'Agent is working', tone: 'active' };
	if (conflicts(r.mergeState)) return { steps: [...steps.slice(0, 3), 'stop'] as Steps, text: 'Conflicts', tone: 'bad' };
	if (checks.state === 'stop') return { steps, text: /failed$/.test(checks.note) && checks.note !== 'Failed' ? plural(checkCounts(r.checks).failed, 'check') + ' failed' : 'Checks failed', tone: 'bad' };
	if (third === 'stop') return { steps, text: 'Changes asked', tone: 'bad' };
	if (r.isDraft || upper(r.state) === 'DRAFT') return { steps, text: 'Draft', tone: 'neutral' };
	if (checks.state === 'run') return { steps, text: 'Checks are running', tone: 'active' };
	const found = r.quickReview?.findings ? plural(r.quickReview.findings, 'finding') : '';
	if (r.ready) {
		const go: Steps = [steps[0], steps[1], third, 'ok'];
		if (third === 'wait' && need) return { steps: go, text: [r.quickReview?.need === 'review' ? 'Read it first' : need.short, found].filter(Boolean).join(', '), tone: 'warning' };
		return { steps: go, text: found ? `Ready, ${found}` : 'Ready', tone: 'good' };
	}
	if (third === 'wait') return { steps, text: 'Needs a review', tone: 'warning' };
	return { steps, text: 'Open', tone: 'neutral' };
}

/** A pull request on a session or a case, which has less to say than one on the board. */
export function trackedWork(pr: TrackedPR): Work {
	const over = ended(pr.state);
	if (over) return over;
	if (pr.failing) return { steps: ['done', 'stop', '', ''], text: 'Checks failed', tone: 'bad' };
	return { steps: ['done', '', '', ''], text: pr.isDraft ? 'Draft' : 'Open', tone: 'neutral' };
}

/** The pull request that says most about a session: one that is open before one that ended. */
export const leadPR = (prs: TrackedPR[] | undefined) => prs?.find((p) => !/^(merged|closed)$/i.test(p.state ?? '')) ?? prs?.at(-1);

/** A session. activity is what its run does now, where that is known. */
export function sessionWork(s: Pick<SessionRow, 'running' | 'label' | 'prs'>, activity?: string): Work {
	const pr = leadPR(s.prs);
	if (s.running) return { steps: pr && !ended(pr.state) ? ['run', ...trackedWork(pr).steps.slice(1)] as Steps : ['run', '', '', ''], text: activity || 'Running', tone: 'active' };
	if (pr) {
		const w = trackedWork(pr);
		// The session's own label says more than that the pull request is open.
		if (w.text === 'Open' && s.label) return { ...w, ...labelWork(s.label) };
		return w;
	}
	return { steps: ['', '', '', ''], ...labelWork(s.label) };
}

const LABELS = new Map<string, { text: string; tone: Tone }>([
	['needs_review', { text: 'Needs review', tone: 'warning' }],
	['blocked', { text: 'Blocked', tone: 'bad' }]
]);
function labelWork(raw: string | undefined): { text: string; tone: Tone } {
	return LABELS.get(raw ?? '') ?? { text: label(raw), tone: 'neutral' };
}

export const runWork = (r: ActiveRun): Work => ({ steps: ['run', '', '', ''], text: r.activity || 'Running', tone: 'active' });

/** Something that waits for the viewer. Only the reason is known about it. */
export function todayWork(i: TodayItem): Work {
	const why = i.reasons ?? [];
	const pr = !!i.prNumber;
	const steps: Steps = [pr ? 'done' : '', why.includes('ci') ? 'stop' : '', why.includes('review') ? 'wait' : '', ''];
	if (why.includes('ci')) return { steps, text: 'Checks failed', tone: 'bad' };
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
	const gh = checksStep(d.checks);
	const mine = d.serverChecks?.old ? '' : upper(d.serverChecks?.run?.status);
	// The checks on this server count too. GitHub may not have heard of them.
	const checks: { state: Step; note: string } =
		gh.state === 'stop' ? gh
		: mine === 'FAILED' ? { state: 'stop', note: 'Failed' }
		: mine === 'RUNNING' || mine === 'QUEUED' ? { state: 'run', note: 'Running' }
		: gh.state === '' && mine === 'PASSED' ? { state: 'done', note: 'Passed' }
		: gh;
	const review = upper(d.reviewDecision);
	const third: { state: Step; note: string } =
		review === 'CHANGES_REQUESTED' || d.teamRollup === 'changes_requested' ? { state: 'stop', note: 'Changes asked' }
		: review === 'REVIEW_REQUIRED' ? { state: 'wait', note: 'Needed' }
		: d.quickReview?.need === 'review' && !d.quickReview.old ? { state: 'wait', note: 'Read it first' }
		: d.quickReview?.need === 'look' && !d.quickReview.old ? { state: 'wait', note: 'Take a look' }
		: review === 'APPROVED' || d.teamRollup === 'approved' ? { state: 'done', note: review === 'APPROVED' ? 'Approved' : 'Team approved' }
		: { state: '', note: 'Not yet' };
	const ready = state === 'OPEN' && !d.isDraft && /^(CLEAN|BEHIND|MERGEABLE)$/.test(upper(d.mergeStateStatus)) && checks.state !== 'stop' && checks.state !== 'run' && (checks.state === 'done' || checkCounts(d.checks).none) && third.state !== 'stop' && review !== 'REVIEW_REQUIRED';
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
