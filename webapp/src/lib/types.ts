// Response shapes of the signed-in JSON API (docs/user-api.md). The server omits
// or empties fields freely, so everything that is not an identifier is optional.

export interface WhoAmI {
	actorId: string;
	displayName: string;
	role: string;
	/** Needed on every write. */
	csrf: string;
	/** False when the server runs without logins. */
	authEnabled: boolean;
	/** Where the server is reached from outside, when that is set. */
	publicBaseURL?: string;
	/** There is a Discord bot. */
	discordEnabled?: boolean;
	projects: string[];
	features: Features;
	capabilities: Record<string, Caps>;
}

export interface Features {
	githubWrites: boolean;
	merge: boolean;
	startSessions: boolean;
	prReviews: boolean;
	deploy: boolean;
	storage: boolean;
	projectAgent?: boolean;
}

export interface Caps {
	investigate?: boolean;
	draftCustomerReply?: boolean;
	fileEscalation?: boolean;
	safeOps?: boolean;
	startSessions?: boolean;
	githubWrites?: boolean;
	merge?: boolean;
	approve?: boolean;
	adminProject?: boolean;
	canShip?: boolean;
	canMergePRs?: boolean;
}

/** An account that has a picture. */
export interface PersonPicture {
	id: string;
	version: string;
	githubLogin?: string;
}

export interface ProjectList {
	projects: ProjectName[];
	runs?: ActiveRun[];
}

export interface ProjectName {
	name: string;
	running?: number;
	queued?: number;
	openPRs?: number;
	checksFailing?: number;
	sessions?: number;
	lastActivity?: string;
	inactive?: boolean;
}

export interface ActiveRun {
	sessionId: string;
	project?: string;
	elapsed?: string;
	queueLen?: number;
	activity?: string;
	/** The fields below are on the project list's runs only. */
	goal?: string;
	startedById?: string;
	startedByName?: string;
	startedAt?: string;
	sessionKind?: string;
	askPrKey?: string;
	prs?: TrackedPR[];
	ownerName?: string;
	openQuestionCount?: number;
	/** It went to the main branch without a pull request. */
	shippedAt?: string;
}

export interface ProjectOverview {
	project: string;
	running?: number;
	queued?: number;
	openPRs?: number;
	checksFailing?: number;
	casesOpen?: number;
	investigate?: number;
	engineering?: number;
	draft?: number;
	closed?: number;
	intake?: number;
	answered?: number;
	fixing?: number;
	shipping?: number;
	runs?: ActiveRun[];
	recent?: SessionRow[];
	recentShown?: number;
	forcePushTargets?: boolean;
	defaultMode?: string;
	githubRepos?: GitHubRepoRef[];
	errorSources?: ErrorSource[];
	checksEnabled?: boolean;
	linearEnabled?: boolean;
	clickUpEnabled?: boolean;
	deployEnabled?: boolean;
	storageEnabled?: boolean;
	folderEnabled?: boolean;
	/** Known only for an hour after somebody listed them. */
	openIssues?: number;
	/** The list was full, so there can be more. */
	openIssuesAtLeast?: boolean;
	schedulesActive?: number;
	/** Found by the error watch in the last 24 hours. */
	newErrors?: number;
	deploysRunning?: number;
}

/** GET /counts, over every project the viewer may see. */
export interface NavCounts {
	casesOpen?: number;
	/** Team reviews that wait for the viewer. */
	reviewsWaiting?: number;
}

export interface ErrorSource {
	src: string;
	label?: string;
}

export interface GitHubRepoRef {
	owner: string;
	repo: string;
}

export interface QueueItem {
	taskId: string;
	authorId?: string;
	authorName?: string;
	mode?: string;
	intent?: string;
	position?: number;
	/** The whole message. */
	prompt?: string;
	/** Its author can change it. */
	editable?: boolean;
	/** The names of the files that go along. */
	files?: string[];
}

export interface SessionRow {
	sessionId: string;
	project?: string;
	goal?: string;
	label?: string;
	mode?: string;
	ownerId?: string;
	ownerName?: string;
	running?: boolean;
	updatedAt?: string;
	url?: string;
	watcherIds?: string[];
	watching?: boolean;
	caseKey?: string;
	turnCount?: number;
	lastUser?: string;
	lastPrompt?: string;
	prs?: TrackedPR[];
	phase?: string;
	resolution?: string;
	sessionKind?: string;
	openQuestionCount?: number;
	/** It went to the main branch without a pull request. */
	shippedAt?: string;
}

export interface SessionList {
	sessions: SessionRow[];
	total?: number;
	unfilteredTotal?: number;
}

export interface SessionSpend {
	turns?: number;
	tokens?: number;
	dollars?: number;
	hasCost?: boolean;
	partial?: boolean;
	unpriced?: number;
}

export interface BoundSession {
	sessionId: string;
	goal?: string;
	label?: string;
	ownerId?: string;
	ownerName?: string;
	sessionKind?: string;
	busy?: boolean;
	queueLen?: number;
}

export interface SessionOverlap {
	sessionId: string;
	goal?: string;
	ownerId?: string;
	ownerName?: string;
	running?: boolean;
	/** unknown is for changes that are not committed yet. */
	state: 'conflict' | 'clean' | 'unknown';
	files: string[];
	fileCount: number;
	pr?: { owner: string; repo: string; number: number };
}

export interface SessionDetail {
	sessionId: string;
	project?: string;
	goal?: string;
	mode?: string;
	label?: string;
	ownerId?: string;
	ownerName?: string;
	running?: boolean;
	queueLen?: number;
	activity?: string;
	prs?: TrackedPR[];
	url?: string;
	discordUrl?: string;
	turns?: Turn[];
	caseKey?: string;
	phase?: string;
	engineerId?: string;
	casePhase?: string;
	closed?: boolean;
	watcherIds?: string[];
	watching?: boolean;
	coOwnerIds?: string[];
	openQuestions?: OpenQuestion[];
	openQuestionCount?: number;
	elapsed?: string;
	phases?: string;
	startedAt?: string;
	files?: SessionFile[];
	runFiles?: SessionFile[];
	artifacts?: SessionFile[];
	queue?: QueueItem[];
	spend?: SessionSpend;
	agent?: string;
	/** Auto has still to choose the model. */
	autoPending?: boolean;
	autoReason?: string;
	/** Other sessions that change the same files, the ones that conflict first. */
	overlaps?: SessionOverlap[];
	/** What started it, when nobody did. */
	schedule?: { id: string; name: string };
	model?: string;
	lastVerify?: LastVerify;
	canVerify?: boolean;
	verifying?: boolean;
	verifyRunId?: string;
	/** Secrets of the project that are in commits of this session. */
	secretFinds?: { name: string; repo?: string; file?: string; commit: string; at?: string }[];
	/** Why the work of a session without a pull request was not pushed. */
	shipBlocked?: string;
	completion?: SessionCompletion;
	turnCount?: number;
	/** What the newest run wrote when it ended without a reply. */
	transcript?: string;
	/** False when only the history of the session is left. */
	stored?: boolean;
	notice?: string;
	origin?: string;
	hasWorktree?: boolean;
	worktreeCleaned?: boolean;
	labelManual?: boolean;
	issues?: BoundIssue[];
	/** The one repository (owner/name) it works in, when the project has several. */
	repo?: string;
}

/** How far a pull request is, for a row in a list. What is not known is left out, and is not a "no". */
export interface PRFacts {
	state: 'open' | 'draft' | 'merged' | 'closed';
	/** The words of the ship board. */
	status?: string;
	ready: boolean;
	/** GitHub's checks and those of this server together. */
	checks?: 'passed' | 'failed' | 'running' | 'none';
	checksPassed?: number;
	checksFailed?: number;
	checksRunning?: number;
	/** What GitHub counts, and a request for changes by the team. */
	review?: 'approved' | 'changes' | 'waiting' | 'none';
	/** The verdict of the team in grokwork, which GitHub does not count. */
	teamReview?: string;
	conflicts?: boolean;
	/** GitHub's word for it, such as CLEAN, DIRTY, or BEHIND. */
	mergeState?: string;
	/** Somebody asked for the merge. */
	merging?: boolean;
	old?: boolean;
	/** Findings of the quick review of this commit. */
	findings?: number;
	/** How closely a person has to read it. */
	need?: string;
}

export interface TrackedPR {
	number?: number;
	url?: string;
	state?: string;
	owner?: string;
	repo?: string;
	failing?: boolean;
	isDraft?: boolean;
	title?: string;
	facts?: PRFacts;
}

export interface BoundIssue {
	displayRef?: string;
	keyword?: string;
	url?: string;
	owner?: string;
	repo?: string;
	number?: number;
	provider?: string;
	title?: string;
	identifier?: string;
	customId?: string;
	clickUpId?: string;
}

export interface SessionCompletion {
	status?: string;
	fileCount?: number;
	insertions?: number;
	deletions?: number;
	uncommitted?: boolean;
	risky?: string[];
	projectFiles?: string[];
	projectFilesShared?: boolean;
}

export interface LastVerify {
	name?: string;
	ok?: boolean;
	exitCode?: number;
	at?: string;
	summary?: string;
	logTail?: string;
	/** The check run with the whole logs. */
	runId?: string;
}

export interface Turn {
	n?: number;
	at?: string;
	user?: string;
	userId?: string;
	prompt?: string;
	response?: string;
	status?: string;
	error?: string;
	elapsed?: string;
	exitCode?: number;
	sessionId?: string;
	files?: SessionFile[];
	artifacts?: SessionFile[];
	/** Messages that the agent suggests to send after this one. */
	next?: string[];
}

export interface SessionFile {
	name: string;
	kind?: string;
	contentType?: string;
	size?: number;
	/** It made room for newer files of the same chat, so it cannot be opened. */
	gone?: boolean;
}

export interface OpenQuestion {
	id: string;
	text?: string;
	status?: string;
	answer?: string;
	options?: string[];
}

export interface StartResult {
	sessionId: string;
	status?: string;
	queuePos?: number;
	created?: boolean;
	url?: string;
	discordUrl?: string;
}

export interface InboxList {
	items: InboxItem[];
}

export interface InboxItem {
	seq: number;
	at?: string;
	kind: string;
	subject?: string;
	body?: string;
	url?: string;
	unitId?: string;
	project?: string;
	unread?: boolean;
}

export interface MessagePerson {
	id: string;
	name: string;
	canAnswer?: boolean;
}

export interface ConversationRow {
	id: string;
	project: string;
	subject: string;
	people: MessagePerson[];
	unread: boolean;
	archived: boolean;
	count: number;
	updatedAt: string;
	/** Somebody offers them work and waits for an answer. */
	waitsForYou: boolean;
	last: { from: string; name: string; text: string; via?: string; event?: string; offer?: boolean; files?: number };
	/** The caller's own, which nobody else sees. */
	reminder?: { at: string; sent: boolean };
	/** Where a search found it, when that is in a message and not in the subject or a name. */
	match?: { messageId: string; from: string; name: string; text: string; file: string };
}

export interface ConversationList {
	box: string;
	conversations: ConversationRow[];
	matched: number;
	/** In the whole inbox, whatever the box. A search leaves it out. */
	unread?: number;
}

export interface Offer {
	sessionId: string;
	to: string;
	toName: string;
	state: 'open' | 'accepted' | 'declined' | 'withdrawn' | 'ended';
	asEngineer?: boolean;
	canAnswer: boolean;
	canWithdraw: boolean;
}

export interface PersonMessage {
	id: string;
	at: string;
	from: string;
	name: string;
	mine: boolean;
	text?: string;
	/** Which agent wrote it, or empty for the person. */
	via?: string;
	event?: string;
	sessionId?: string;
	offer?: Offer;
	files?: { id: string; name: string; size: number; contentType?: string }[];
}

export interface Conversation extends ConversationRow {
	messages: PersonMessage[];
	canWrite: boolean;
	/** The caller wrote last, and waits for an answer. */
	canRemind: boolean;
	link?: { kind: 'session' | 'case' | 'pr' | 'issue'; ref?: string; title?: string; url?: string; sessionId?: string };
}

export interface TodayBoard {
	project?: string;
	waiting?: TodayItem[];
	sessions?: SessionRow[];
	waitingMatched?: number;
	waitingShown?: number;
	ready?: ShipRow[];
	readyMatched?: number;
	oldPrs?: number;
	conflicts?: ShipRow[];
	conflictsMatched?: number;
	sessionMatched?: number;
	sessionShown?: number;
}

export interface TodayItem {
	/** Who the work belongs to. */
	ownerName?: string;
	prTitle?: string;
	kind?: string;
	sessionId?: string;
	project?: string;
	title?: string;
	caseKey?: string;
	url?: string;
	reasons?: string[];
	updatedAt?: string;
	decisionText?: string;
	prNumber?: number;
	prUrl?: string;
	facts?: PRFacts;
}

export interface SearchResponse {
	query?: string;
	redirect?: SearchRedirect;
	groups?: SearchGroup[];
	shown?: number;
	total?: number;
	kindCap?: number;
	commitScan?: number;
	commitsSearched?: boolean;
	commitRepo?: string;
	commitRef?: string;
	commitNote?: string;
}

export interface SearchRedirect {
	sessionId?: string;
	project?: string;
	caseKey?: string;
}

export interface SearchGroup {
	kind?: string;
	label?: string;
	hits?: SearchHit[];
	total?: number;
	capped?: boolean;
}

export interface SearchHit {
	kind?: string;
	title?: string;
	detail?: string;
	mono?: string;
	project?: string;
	badge?: string;
	href?: string;
	at?: string;
	prs?: TrackedPR[];
}

export interface CaseList {
	cases: CaseRow[];
	shown?: number;
	openTotal?: number;
	total?: number;
	intake?: number;
	investigate?: number;
	answered?: number;
	fixing?: number;
	shipping?: number;
	closed?: number;
	mine?: number;
	unassigned?: number;
	breached?: number;
}

export interface CaseRow {
	sessionId: string;
	project?: string;
	caseKey?: string;
	phase?: string;
	severity?: string;
	title?: string;
	customerRef?: string;
	ownerName?: string;
	engineerName?: string;
	reporterName?: string;
	origin?: string;
	discordUrl?: string;
	updatedAt?: string;
	needsEngineer?: boolean;
	slaBreached?: boolean;
	slaHeld?: boolean;
	slaBadge?: string;
	slaDetail?: string;
	prNumber?: number;
	prState?: string;
	prChecksFailing?: boolean;
	running?: boolean;
	queue?: number;
	customerUpdate?: string;
	dossierSummary?: string;
	resolution?: string;
	prs?: TrackedPR[];
}

export interface CaseDetail {
	sessionId: string;
	project?: string;
	caseKey?: string;
	phase?: string;
	severity?: string;
	customerTitle?: string;
	customerRef?: string;
	customerUpdate?: string;
	resolution?: string;
	reporterId?: string;
	reporterName?: string;
	engineerId?: string;
	engineerName?: string;
	ownerId?: string;
	coOwnerIds?: string[];
	closed?: boolean;
	goal?: string;
	related?: RelatedCase[];
	sla?: CaseSLA;
	resolutionNote?: string;
	dossier?: CaseDossier;
	intakeSource?: string;
	ownerName?: string;
	discordUrl?: string;
	running?: boolean;
	shipBlocked?: string;
	prs?: TrackedPR[];
	issues?: BoundIssue[];
	openQuestions?: OpenQuestion[];
	artifacts?: SessionFile[];
	runFiles?: SessionFile[];
	needsEngineer?: boolean;
	openedAt?: string;
	/** The notes it was filed with, or the first message when there are none (intake is false). */
	report?: CaseText & { intake?: boolean };
	/** Came with the first message. */
	reportFiles?: SessionFile[];
	lastReply?: CaseText & { turn?: number; at?: string; kind?: string };
	/** Newest first. */
	events?: CaseEvent[];
}

export interface CaseText {
	text?: string;
	truncated?: boolean;
}

export interface CaseEvent {
	at: string;
	kind: 'opened' | 'run' | 'replied' | 'answered' | 'escalated' | 'pr' | 'shipped' | 'reopened' | 'closed' | (string & {});
	by?: string;
	/** Runs in a row are one event. */
	count?: number;
	status?: string;
	owner?: string;
	repo?: string;
	number?: number;
	sha?: string;
	resolution?: string;
}

export interface RelatedCase {
	caseKey?: string;
	sessionId?: string;
	title?: string;
	phase?: string;
	inbound?: boolean;
}

export interface CaseSLA {
	active?: boolean;
	breached?: boolean;
	held?: boolean;
	badge?: string;
	detail?: string;
	firstResponse?: SLAClock;
	resolution?: SLAClock;
}

export interface SLAClock {
	active?: boolean;
	stopped?: boolean;
	held?: boolean;
	breached?: boolean;
	targetMinutes: number;
	elapsedMinutes: number;
	/** Only while it runs. */
	dueAt?: string;
}

export interface CaseDossier {
	summary?: string;
	reproSteps?: string[];
	environment?: string;
	evidence?: string[];
	hypotheses?: string[];
	knownBugHits?: string[];
	nextActions?: string[];
	updatedAt?: string;
}

export interface IssueList {
	issues: IssueRow[];
	owner?: string;
	repo?: string;
}

export interface IssueRow {
	number: number;
	title?: string;
	state?: string;
	author?: string;
	workState?: string;
	url?: string;
	body?: string;
	labels?: string[];
	comments?: CommentRow[];
	sessions?: BoundSession[];
	fixHits?: BoundSession[];
	tasklist?: TasklistItem[];
	tasklistDone?: number;
	tasklistTotal?: number;
	plan?: boolean;
	linkedPRs?: IssueLinkedPR[];
	truncated?: boolean;
	createdAt?: string;
	updatedAt?: string;
}

export interface IssueLinkedPR {
	number: number;
	url?: string;
	title?: string;
	state?: string;
	isDraft?: boolean;
	owner?: string;
	repo?: string;
}

export interface TasklistItem {
	text?: string;
	checked?: boolean;
	rawLine?: string;
	sessionUrl?: string;
	threadId?: string;
}

export interface CommentRow {
	author?: string;
	body?: string;
	url?: string;
	createdAt?: string;
}

export interface LinearList {
	issues: LinearIssue[];
	team?: string;
}

export interface NoteBy {
	actorId: string;
	name?: string;
	/** Set when an agent in this session made the change. */
	sessionId?: string;
}

/** What agents keep for later sessions on a project. */
export interface Note {
	name: string;
	description: string;
	/** Left out of lists. */
	body?: string;
	revision: number;
	createdAt: string;
	createdBy: NoteBy;
	updatedAt: string;
	updatedBy: NoteBy;
	deletedAt?: string;
	deletedBy?: NoteBy;
	/** How often agents opened it. Left out while nothing was counted in this project. */
	reads?: number;
	lastReadAt?: string;
}

/** A note that a model wrote from past sessions, waiting for a person. */
export interface SuggestedNote {
	id: string;
	name: string;
	description: string;
	body: string;
	sessions: { sessionId: string; goal?: string }[];
}

export interface SuggestedNoteList {
	suggestions: SuggestedNote[];
	running: boolean;
	/** Sessions that were not read for notes yet. */
	unread: number;
	at?: string;
	error?: string;
}

export interface NoteList {
	notes: Note[];
	enabled: boolean;
	limit: number;
	/** When counting reads began. */
	readsSince?: string;
}

export interface LinearIssue {
	identifier: string;
	title?: string;
	state?: string;
	url?: string;
	description?: string;
	teamKey?: string;
	workState?: string;
	sessions?: BoundSession[];
	fixHits?: BoundSession[];
}

export interface ClickUpList {
	tasks?: ClickUpTask[];
	issues?: ClickUpTask[];
	listId?: string;
}

export interface ClickUpTask {
	id: string;
	title?: string;
	name?: string;
	status?: string;
	url?: string;
	description?: string;
	customId?: string;
	workState?: string;
	sessions?: BoundSession[];
	fixHits?: BoundSession[];
}

export interface ErrorList {
	errors?: ErrorRow[];
	groups?: ErrorRow[];
	nextCursor?: string;
	src?: string;
	sources?: ErrorSource[];
	watch?: ErrorWatch;
}

/** The state of a project's error watch. */
export interface ErrorWatch {
	enabled: boolean;
	stopped?: string;
	owner?: string;
	limit: number;
	/** Investigations in the last 24 hours. */
	started: number;
	sources: { src: string; label: string; checkedAt?: string; error?: string }[];
	workflows?: DeployWorkflow[];
}

/** A GitHub Actions workflow whose good runs the error watch takes for deploys. */
export interface DeployWorkflow {
	repo: string;
	workflow: string;
	env: string;
	/** Empty is the main branch. */
	branches?: string[];
	title?: string;
	checkedAt?: string;
	error?: string;
	/** Missing when no run matches. */
	lastRunAt?: string;
}

/** What the error watch knows about an error it found. */
export interface ErrorFound {
	foundAt: string;
	sessionId?: string;
	note?: string;
	cause?: string;
	running?: boolean;
	/** workflow and url are set for a run of GitHub Actions, and repo while it has a page here. */
	deploy?: { runId: string; workflow?: string; url?: string; repo?: string; service?: string; env?: string; shortSha?: string; endedAt: string; prs: { owner: string; repo: string; number: number; title?: string; facts?: PRFacts }[] };
}

export interface ErrorAfterDeploy {
	src: string;
	id: string;
	title?: string;
	location?: string;
	resource?: string;
	cause?: string;
	env?: string;
	firstSeen?: string;
}

export interface ErrorEvent {
	timestamp?: string;
	message?: string;
	culprit?: string;
	extra?: string;
}

export interface ErrorRow {
	id: string;
	title?: string;
	name?: string;
	src?: string;
	provider?: string;
	location?: string;
	resource?: string;
	count?: number;
	status?: string;
	url?: string;
	culprit?: string;
	lastSeen?: string;
	sample?: string;
	recent?: ErrorEvent[];
	sessions?: BoundSession[];
	fixHits?: BoundSession[];
	/** What an investigation on Grok can't do here. */
	investigateNote?: string;
	watch?: ErrorFound;
}

export interface ShipBoard {
	rows: ShipRow[];
	open?: number;
	draft?: number;
	checksFailing?: number;
	changesRequested?: number;
	approved?: number;
	merged?: number;
	closed?: number;
	total?: number;
	ready?: number;
	old?: number;
	conflicts?: number;
}

/** Who hears that a pull request is ready to merge: the people who worked on it, and
 * the viewer for every one in the project when `all` is on. */
export interface ReadyNotices {
	available: boolean;
	all: boolean;
}

export interface WeeklySummary {
	/** Monday and Sunday, UTC, as "2006-01-02". */
	from: string;
	to: string;
	current: boolean;
	/** Pull requests that wait for a merge now. Only in the current week. */
	readyNow: number;
	total: WeeklyRow;
	projects: WeeklyRow[];
	merges: WeeklyMerge[];
	notice: { available: boolean; on: boolean };
}

export interface WeeklyRow extends WeeklyNumbers {
	/** The week before, up to the same moment while the week is not over. */
	before: WeeklyNumbers;
}

export interface WeeklyNumbers {
	project: string;
	empty: boolean;
	merged: number;
	/** Merged at a time that is not recorded, possibly in this week. */
	undated: number;
	shipped: number;
	toMerge: WeeklyWait;
	toReply: WeeklyWait;
	runs: number;
	rework: number;
	reworkMinimum: boolean;
	dollars: number;
	priced: number;
	unpriced: number;
	unreported: number;
}

/** In seconds. */
export interface WeeklyWait {
	count: number;
	typical: number;
	longest: number;
	total: number;
	minimum: boolean;
}

export interface WeeklyMerge {
	project: string;
	owner: string;
	repo: string;
	number: number;
	title: string;
	at: string;
}

export interface ScheduleRun {
	at: string;
	sessionId?: string;
	running?: boolean;
	label?: string;
	goal?: string;
	by?: string;
	skipped?: string;
	error?: string;
	prs?: TrackedPR[];
	/** What the session has cost so far. Left out when nothing is known. */
	costUsd?: number;
	/** Models whose cost is not known: costUsd is then a minimum. */
	unpriced?: string[];
}

/** A task that a project runs at set times. */
export interface Schedule {
	id: string;
	name: string;
	prompt: string;
	mode?: string;
	model?: string;
	every: 'hour' | 'day' | 'week' | 'month';
	/** HH:MM in timezone. */
	time: string;
	timezone: string;
	/** 0 is Sunday. */
	days?: number[] | null;
	day?: number;
	/** The same in words. */
	when: string;
	limitUsd?: number;
	spentUsd?: number;
	unpriced?: string[] | null;
	ownerId: string;
	ownerName?: string;
	canManage?: boolean;
	paused?: boolean;
	/** Why the server paused it. */
	stopped?: string;
	nextAt?: string;
	runs: ScheduleRun[];
}

/** A small model's first look at a pull request. */
export interface QuickReview {
	running?: boolean;
	canRun?: boolean;
	automatic?: boolean;
	error?: string;
	failedAt?: string;
	headSha?: string;
	/** It is about a commit before the one shown. */
	old?: boolean;
	at?: string;
	model?: string;
	summary?: string;
	check?: string[];
	findings?: { severity: string; file?: string; line?: number; title: string; detail?: string }[];
	high?: number;
	deep?: boolean;
	deepReason?: string;
	/** How closely a person has to read it: none, look, review, or wait. Left out when it is not known. */
	need?: string;
	reasons?: { need: string; text: string; files?: string[] }[];
	/** The session that was asked to fix the findings. */
	fixSession?: string;
	sensitive?: string[];
	files?: number;
	unread?: string[];
}

/** One run of a deep review. */
export interface DeepReviewRun {
	sessionId: string;
	state: 'running' | 'done' | 'failed' | 'stopped';
	headSha?: string;
	/** It is about a commit before the one shown. */
	old?: boolean;
	by?: string;
	byId?: string;
	model?: string;
	startedAt?: string;
	endedAt?: string;
	activity?: string;
	elapsed?: string;
	error?: string;
	stoppedBy?: string;
}

export interface DeepReviewResult extends DeepReviewRun {
	summary?: string;
	findings?: { severity: string; file?: string; line?: number; title: string; detail?: string }[];
	/** How many findings are critical or high. */
	high?: number;
	notCovered?: string;
	commentUrl?: string;
	commentError?: string;
	/** The session that was asked to fix the findings. */
	fixSession?: string;
}

export interface PRDeepReview {
	/** The newest one, whatever became of it. */
	run?: DeepReviewRun;
	/** The newest one that finished. */
	result?: DeepReviewResult;
	defaultModel?: string;
	/** Why none can start now. */
	blocked?: string;
	/** Why the quick review suggests one. */
	suggested?: string;
}

export interface ShipRow {
	quickReview?: { running?: boolean; summary?: string; findings?: number; high?: number; deep?: boolean; need?: string; reason?: string };
	deepReview?: { running?: boolean };
	ready?: boolean;
	old?: boolean;
	mergeJob?: MergeJob;
	sessionId?: string;
	project?: string;
	number?: number;
	title?: string;
	state?: string;
	checks?: string;
	review?: string;
	ghOwner?: string;
	ghRepo?: string;
	checksFailing?: boolean;
	isDraft?: boolean;
	ownerId?: string;
	ownerName?: string;
	goal?: string;
	createdAt?: string;
	mergeState?: string;
	teamRollup?: string;
	fromCase?: boolean;
	imported?: boolean;
	sessionCount?: number;
	running?: boolean;
	label?: string;
	queue?: number;
	teamReviewSummary?: string;
	caseTitle?: string;
	casePhase?: string;
	labelManual?: boolean;
	facts?: PRFacts;
}

/** One check of a pull request that ran on this server. */
export interface ServerCheck {
	name: string;
	dir?: string;
	run: string;
	status: string;
	exitCode?: number;
	error?: string;
	/** The log is longer than what is kept. */
	logCut?: boolean;
	seconds?: number;
	/** The run on the same files that this result was taken over from. */
	from?: string;
}

export interface ChecksRun {
	id: string;
	project?: string;
	owner: string;
	repo: string;
	number: number;
	/** The checks are of the files of this session, and not of a pull request. */
	session?: string;
	title?: string;
	branch?: string;
	base?: string;
	sha: string;
	status: string;
	note?: string;
	checks: ServerCheck[];
	by?: string;
	byName?: string;
	/** The session's agent asked for it. */
	agent?: boolean;
	/** It ran before a push without a pull request. */
	ship?: boolean;
	/** Where the base branch was. */
	baseSha?: string;
	/** That had newer changes, so the two were checked merged. */
	merged?: boolean;
	/** They do not merge, so the branch was checked alone. */
	conflict?: boolean;
	queuedAt: string;
	startedAt?: string;
	seconds?: number;
	/** Why nothing starts now. */
	waiting?: string;
	/** The pull request changes the checks file. */
	ownFile?: boolean;
	/** Why GitHub was not told. */
	reportError?: string;
	/** The project tells GitHub of results. Left out for the checks of a session. */
	reports?: boolean;
	/** GitHub was told something about this run. */
	told?: boolean;
}

export interface ChecksList {
	runs: ChecksRun[];
	enabled: boolean;
	waiting?: string;
}

/** What the main branches of a project say about its checks. */
export interface ChecksFiles {
	file: string;
	repos: { repo: string; found: boolean; error?: string; checks: { name: string; dir?: string; paths?: string[]; run: string }[] }[];
}

export interface PRServerChecks {
	run?: ChecksRun;
	/** The run is for an older commit. */
	old?: boolean;
	/** GitHub hears of the results. */
	reports?: boolean;
	waiting?: string;
}

export interface PRCheckRun {
	name: string;
	/** GitHub's word, such as SUCCESS or IN_PROGRESS. */
	state: string;
	result: 'pass' | 'fail' | 'pending' | 'skipping' | 'cancel' | string;
	url?: string;
	startedAt?: string;
	finishedAt?: string;
}

export interface PRDetail {
	createdAt?: string;
	updatedAt?: string;
	/** The checks on GitHub that `checks` sums up. */
	checkRuns?: PRCheckRun[];
	/** Set when this server runs the project's checks. */
	serverChecks?: PRServerChecks;
	quickReview?: QuickReview;
	deepReview?: PRDeepReview;
	/** New errors that came after a deploy with this pull request. */
	errorsAfterDeploy?: ErrorAfterDeploy[];
	project?: string;
	owner?: string;
	repo?: string;
	number?: number;
	title?: string;
	state?: string;
	isDraft?: boolean;
	url?: string;
	body?: string;
	author?: string;
	headSha?: string;
	headRef?: string;
	baseRef?: string;
	reviewDecision?: string;
	checks?: string;
	mergeable?: string;
	mergeStateStatus?: string;
	githubUrl?: string;
	additions?: number;
	deletions?: number;
	changedFiles?: number;
	commentsOmitted?: number;
	truncated?: boolean;
	comments?: CommentRow[];
	teamRollup?: string;
	teamReviews?: TeamReview[];
	pendingReviewRequests?: ReviewRequest[];
	mergeJob?: MergeJob;
	mergeMethod?: string;
	/** Who may be asked for a team review. */
	reviewers?: { id: string; name?: string }[];
	sessions?: BoundSession[];
	fixHits?: BoundSession[];
}

export interface TeamReview {
	id: string;
	verdict?: string;
	body?: string;
	reviewerId?: string;
	reviewerName?: string;
	at?: string;
	headSha?: string;
	ghCommentUrl?: string;
	ghMirrorErr?: string;
}

export interface ReviewRequest {
	id: string;
	reviewerId?: string;
	reviewerName?: string;
	requesterId?: string;
	requesterName?: string;
	note?: string;
}

export interface MergeJob {
	status?: string;
	phase?: string;
	error?: string;
	fixThreadId?: string;
	active?: boolean;
	/** Merges that go before this one in the queue. */
	ahead?: number;
}

export interface ReviewList {
	reviews?: ReviewRow[];
	items?: ReviewRow[];
	pending?: number;
}

export interface ReviewRow {
	id: string;
	owner?: string;
	repo?: string;
	number?: number;
	project?: string;
	status?: string;
	note?: string;
	stale?: boolean;
	requesterId?: string;
	requesterName?: string;
	createdAt?: string;
	headSha?: string;
	headNow?: string;
	state?: string;
	title?: string;
	facts?: PRFacts;
}

/** A file of a project folder that is in none of its repositories. */
export interface FolderFile {
	path: string;
	size: number;
	at: string;
	noHistory?: boolean;
}
export interface FolderChange {
	id: string;
	at: string;
	kind: 'run' | 'outside' | 'person';
	sessionId?: string;
	shared?: boolean;
	actorId?: string;
	actorName?: string;
	files: { path: string; status: 'added' | 'changed' | 'deleted' }[];
}

export interface DiffIndex {
	files: DiffFile[];
	totalAdds?: number;
	totalDels?: number;
	truncated?: boolean;
	base?: string;
	/** Which repository this is, and all of them, when a session works in several. */
	repo?: string;
	repos?: string[];
}

export interface DiffFile {
	path: string;
	oldPath?: string;
	status?: string;
	adds?: number;
	dels?: number;
	binary?: boolean;
	generated?: boolean;
}

export interface DiffFileBody {
	path?: string;
	truncated?: boolean;
	hunks?: DiffHunk[];
	error?: string;
}

export interface DiffHunk {
	header?: string;
	lines?: DiffLine[];
}

export interface DiffLine {
	old?: number;
	new?: number;
	kind?: string;
	text?: string;
}

export interface CommitList {
	commits: CommitRow[];
	hasNext?: boolean;
	ref?: string;
	page?: number;
	refs?: string[];
	openCherryPickJob?: CherryPickJobRef;
	cherryPickTargets?: string[];
}

export interface CherryPickJobRef {
	id: string;
	target?: string;
}

export interface CommitRow {
	sha: string;
	shortSha?: string;
	subject?: string;
	authorName?: string;
	authorEmail?: string;
	authorDate?: string;
	body?: string;
	files?: DiffFile[];
	totalAdds?: number;
	totalDels?: number;
	revertTargets?: RevertTarget[];
	cherryPickTargets?: string[];
}

export interface RevertTarget {
	branch: string;
	pullRequest?: boolean;
}

export interface CommitRevertResult {
	ok?: boolean;
	project?: string;
	status?: string;
	target?: string;
	sha?: string;
	from?: string;
	to?: string;
	branch?: string;
	number?: number;
	url?: string;
	pullRequest?: string;
}

export interface CodeList {
	entries?: CodeEntry[];
	files?: CodeEntry[];
	owner?: string;
	repo?: string;
	ref?: string;
	commit?: string;
	branches?: string[];
	tags?: CodeTag[];
	commits?: CodeCommitChoice[];
	total?: number;
	clipped?: boolean;
	query?: string;
	matches?: CodeMatch[];
	queryShown?: number;
	queryTotal?: number;
	queryClipped?: boolean;
	queryNote?: string;
}

export interface CodeMatch {
	name?: string;
	path?: string;
}

export interface CodeTag {
	ref: string;
	label?: string;
}

export interface CodeCommitChoice {
	sha: string;
	short?: string;
	subject?: string;
}

export interface CodeEntry {
	name?: string;
	path?: string;
	kind?: string;
	size?: number;
	meta?: string;
}

export interface CodeRead {
	path?: string;
	content?: string;
	tooMany?: boolean;
	tooBig?: boolean;
	binary?: boolean;
	linkText?: string;
	mode?: string;
	size?: number;
	commit?: string;
	blob?: string;
	symlink?: boolean;
	submodule?: boolean;
	lfs?: boolean;
	empty?: boolean;
	missingObject?: boolean;
	tokens?: string[][][];
}

export interface CodeRaw {
	path?: string;
	content?: string;
	encoding?: string;
	contentType?: string;
	binary?: boolean;
	symlink?: boolean;
	size?: number;
}

export interface SpendReport {
	total: SpendReportRow;
	byProject?: SpendReportRow[];
	byActor?: SpendReportRow[];
	bySession?: SpendReportRow[];
	byMonth?: SpendReportRow[];
	unpricedModels?: string[];
	partial?: boolean;
	/** One project that has a spending limit. */
	limit?: SpendLimit;
}

export interface SpendLimit {
	/** UTC, "2006-01". */
	month: string;
	limitUsd: number;
	usedUsd: number;
	percent: number;
	atLimit: 'warn' | 'stop';
	reached: boolean;
	resetsAt: string;
	/** Some runs have no known cost, so usedUsd is the least it can be. */
	minimum: boolean;
	unpriced: number;
	unreported: number;
	unpricedModels: string[];
}

export interface SpendReportRow {
	key?: string;
	/** Where the row leads, when that is not its session. */
	url?: string;
	label?: string;
	project?: string;
	turns?: number;
	tokens?: number;
	dollars?: number;
	priced?: number;
	unpriced?: number;
	input?: number;
	cacheRead?: number;
	cacheCreation?: number;
	output?: number;
	models?: string[];
	lastAt?: string;
}

export interface DeployBoard {
	lanes: DeployLane[];
	truncated?: boolean;
	projects?: number;
	live?: number;
	attention?: number;
	scanLimit?: number;
}

export interface DeployLive {
	runId: string;
	sha: string;
	shortSha: string;
	subject?: string;
	ref?: string;
	endedAt?: string;
	actorName?: string;
}

/** How far a deploy is, for a row without its steps. */
export interface DeployProgress {
	runId: string;
	project: string;
	service: string;
	env: string;
	status: string;
	shortSha?: string;
	actorName?: string;
	queuedAt?: string;
	startedAt?: string;
	endedAt?: string;
	stepCount?: number;
	/** Counted from 1. */
	step?: number;
	stepName?: string;
}

/** GET /projects/{project}/deploys/preview?env=&ref=&owner=&repo= */
export interface DeployPreview {
	project: string;
	env: string;
	ref: string;
	sha: string;
	shortSha: string;
	subject?: string;
	services: DeployPreviewService[];
	/** The changes that would go out, newest first, with the services that do not have them yet. */
	commits: (CommitRow & { services: string[] })[];
	/** There are more commits than in the list. */
	clipped: boolean;
	canDeploy: boolean;
}

export interface DeployPreviewService {
	service: string;
	deployable: boolean;
	/** Why it is not. */
	reason?: string;
	live?: DeployLive;
	liveUnknown?: boolean;
	latest?: DeployProgress;
	/** Commits that are not live yet. Left out when nothing is live, or its commit is gone. */
	ahead?: number;
	/** Commits that are live and would go away. */
	behind?: number;
}

/** GET /running */
export interface RunningList {
	runs: ActiveRun[];
	checks: ChecksRun[];
	deploys: DeployProgress[];
	at: string;
}

export interface DeployLane {
	project: string;
	repo?: string;
	service?: string;
	env?: string;
	hasCurrent?: boolean;
	currentUnknown?: boolean;
	latestRunId?: string;
	latestStatus?: string;
	runId?: string;
	sha?: string;
	shortSha?: string;
	subject?: string;
	actor?: string;
	age?: string;
	latest?: DeployProgress;
}

export interface CherryPickJob {
	id: string;
	project?: string;
	target?: string;
	status?: string;
	current?: string;
	picked?: number;
	remaining?: number;
	error?: string;
	files?: CherryPickFile[];
}

export interface CherryPickFile {
	path: string;
	content?: string;
	tooBig?: boolean;
	binary?: boolean;
}

export interface DeployList {
	project?: string;
	deployEnabled?: boolean;
	featureOn?: boolean;
	environments?: string[];
	gated?: Record<string, boolean>;
	/** By environment, for the viewer. */
	canDeploy?: Record<string, boolean>;
	runs: DeployRun[];
	owner?: string;
	repo?: string;
	sha?: string;
	ref?: string;
	canGenerate?: boolean;
	notConfigured?: boolean;
	pipelineError?: string;
	manifestPath?: string;
	repos?: GitHubRepoRef[];
	rows?: DeployPipelineRow[];
}

export interface DeployPipelineRow {
	service: string;
	dir?: string;
	cells?: DeployPipelineCell[];
}

export interface DeployPipelineCell {
	env?: string;
	deployable?: boolean;
	reason?: string;
	steps?: number;
	planned?: DeployPlannedStep[];
	/** What is live there. */
	live?: DeployLive;
	/** Older deploys were not read, so nobody knows whether something is live. */
	liveUnknown?: boolean;
	latest?: DeployProgress;
}

export interface DeployPlannedStep {
	name?: string;
	timeoutMs?: number;
	command?: string;
}

export interface DeployRun {
	id: string;
	project?: string;
	env?: string;
	ref?: string;
	sha?: string;
	shortSha?: string;
	subject?: string;
	status?: string;
	error?: string;
	currentStep?: number;
	service?: string;
	actorName?: string;
	actorId?: string;
	steps?: DeployStep[];
	redeployOf?: string;
	refCheck?: string;
	queuedAt?: string;
	supersededBy?: string;
	canDeploy?: boolean;
	/** What is live there. */
	live?: DeployLive;
	/** Older deploys were not read, so nobody knows whether something is live. */
	liveUnknown?: boolean;
}

export interface DeployStep {
	name?: string;
	status?: string;
	error?: string;
	exitCode?: number;
	logTrunc?: boolean;
}

export interface DeployLog {
	log?: string;
	clipped?: boolean;
	name?: string;
}

export interface ActionsList {
	workflows?: WorkflowRow[];
	runs?: ActionRun[];
}

export interface WorkflowRow {
	id?: number;
	name?: string;
	path?: string;
	state?: string;
	dispatchable?: boolean;
	inputs?: DispatchInput[];
	branches?: string[];
	locked?: boolean;
}

export interface DispatchInput {
	name: string;
	description?: string;
	required?: boolean;
	default?: string;
	type?: string;
	options?: string[];
}

export interface ActionRun {
	id: number;
	title?: string;
	workflowName?: string;
	status?: string;
	conclusion?: string;
	branch?: string;
	headSha?: string;
	event?: string;
	attempt?: number;
	url?: string;
	createdAt?: string;
}

export interface ActionJobStep {
	name?: string;
	status?: string;
	conclusion?: string;
	number?: number;
}

export interface ActionJob {
	id: number;
	name?: string;
	status?: string;
	conclusion?: string;
	url?: string;
	steps?: ActionJobStep[];
	startedAt?: string;
	completedAt?: string;
	failedStep?: { number: number; name: string };
}

export interface ActionRunDetail {
	id?: number;
	title?: string;
	workflowName?: string;
	status?: string;
	conclusion?: string;
	branch?: string;
	headSha?: string;
	event?: string;
	attempt?: number;
	url?: string;
	jobs?: ActionJob[];
	/** An agent can look for the cause here. A run of a pull request is fixed from its page. */
	canFix?: boolean;
	canRerun?: boolean;
	/** The open pull request of its branch. */
	pr?: { owner: string; repo: string; number: number; title?: string; facts?: PRFacts };
}

export interface AccountPage {
	actorId?: string;
	displayName?: string;
	role?: string;
	githubLogin?: string;
	/** The provider that the picture is from, when it is known. */
	pictureFrom?: string;
	aliases?: string[];
	logins?: AccountLogin[];
	linkingAvailable?: boolean;
	/** Login providers this account has no login from yet. */
	linkOptions?: { key: string; label: string }[];
}

export interface LoginToken {
	id: string;
	created?: string;
	expiry?: string;
	status?: string;
	canRevoke?: boolean;
	readOnly?: boolean;
}

/** A device that gets notices. id is empty in an answer about one that is off. */
export interface PushDevice {
	id: string;
	name: string;
	service: string;
	created: string;
	seen: string;
	/** The last message since the server started, and what went wrong with it. */
	sent?: string;
	problem?: string;
}

export interface PushInfo {
	available: boolean;
	reason?: string;
	publicKey?: string;
	origin?: string;
	devices: PushDevice[];
}

export interface AccountSettings {
	available?: boolean;
	cursorKeySet?: boolean;
	cursorKeySavedAt?: string;
	wakeOn?: boolean;
	actorId?: string;
	messages?: { discord: boolean; canDiscord: boolean };
}

export interface AccountLogin {
	actorId?: string;
	provider?: string;
	label?: string;
	subject?: string;
	name?: string;
	linkedAt?: string;
	handleUnverified?: boolean;
	canonical?: boolean;
}

export interface SkillList {
	skills?: SkillRow[];
}

export interface SkillRow {
	name: string;
	source?: string;
	description?: string;
}

export interface FileList {
	files: StorageFile[];
	configured?: boolean;
	prefix?: string;
	folderOpenURL?: string;
	total?: number;
	clipped?: boolean;
	storageBackend?: string;
	storageBucket?: string;
	storagePrefix?: string;
	storageDriveFolderId?: string;
	storageIsolation?: string;
	storageInherited?: boolean;
	storageDisabled?: boolean;
	storageNotConfigured?: boolean;
}

export interface GrokOriginStatus {
	project?: string;
	state?: string;
	label?: string;
	detail?: string;
}

export interface StorageFile {
	name?: string;
	path?: string;
	key?: string;
	isDir?: boolean;
	size?: number;
	contentType?: string;
	updated?: string;
	openURL?: string;
	kindLabel?: string;
	nativeGoogle?: boolean;
	downloadable?: boolean;
	cannotDownload?: boolean;
}

/** POST /worktrees/prune-idle */
export interface PruneIdleResult {
	ok: boolean;
	count: number;
	/** Idle ones that stay, because their work is nowhere else. */
	kept: number;
}

export interface WorktreeList {
	worktrees?: WorktreeRow[];
	items?: WorktreeRow[];
	idleTTLDays?: number;
}

export interface WorktreeRow {
	threadId: string;
	project?: string;
	branch?: string;
	idleFor?: string;
	busy?: boolean;
	onDisk?: boolean;
	idlePastTTL?: boolean;
	lastActiveAt?: string;
	hasSession?: boolean;
	title?: string;
	ownerName?: string;
	/** Measured in the background. Left out until then. */
	sizeBytes?: number;
	/** Removing it would lose work. Left out while nobody knows. */
	unsaved?: boolean;
}

export interface HistoryList {
	threads?: SessionRow[];
	sessions?: SessionRow[];
}

export interface ModelRate {
	inputPerMTok?: number;
	outputPerMTok?: number;
	cacheReadPerMTok?: number;
	cacheWritePerMTok?: number;
}

export interface APITokenList {
	tokens?: APITokenRow[];
}

export interface APITokenRow {
	id: string;
	label?: string;
}

export interface APITokenMint {
	id?: string;
	secret?: string;
	token?: string;
}

export interface CherryPickResult {
	noop?: boolean;
	ok?: boolean;
	conflict?: boolean;
	jobId?: string;
	files?: string[];
}

export interface ProjectAgentChat {
	project?: string;
	started?: boolean;
	off?: string;
	busy?: boolean;
	elapsed?: string;
	activity?: string;
	prompt?: string;
	liveText?: string;
	older?: number;
	turns?: ProjectAgentTurn[];
	tasks?: ProjectAgentTask[];
	queue?: QueueItem[];
	steps?: NextStep[];
	/** Came with the message that is being answered. */
	runFiles?: SessionFile[];
}

/** What the project's agent does by itself once something else is done. */
export interface NextStep {
	id: string;
	state: 'waiting' | 'held' | 'started' | 'failed' | 'cancelled' | 'cut_off';
	do: 'session_start' | 'session_continue' | 'pr_merge' | 'deploy_trigger';
	/** Such as: Start "Logout page", and: Waits for the merge of "Login fix". */
	what: string;
	waits?: string;
	/** What keeps it waiting, or why it was stopped. */
	why?: string;
	message?: string;
	mode?: string;
	model?: string;
	/** The page of the pull request that it merges. */
	pr?: string;
	/** For a held step: the commit that the person has to accept. */
	commit?: string;
	createdAt?: string;
	endedAt?: string;
}

/** The viewer's chat with one project's agent, with the last thing said in it. */
export interface AgentChatRow {
	project: string;
	at?: string;
	/** Markdown, cut to a few hundred characters. */
	text?: string;
	status?: string;
	/** It has an answer or a notice that the viewer has not read. */
	unread?: boolean;
}

export interface AgentChatList {
	chats: AgentChatRow[];
	/** Projects where the viewer cannot use the agent. */
	off?: string[];
}

export interface ProjectAgentTurn {
	n?: number;
	at?: string;
	prompt?: string;
	files?: SessionFile[];
	response?: string;
	status?: string;
	error?: string;
	runKind?: string;
	next?: string[];
}

export interface ProjectAgentTask {
	sessionId: string;
	project?: string;
	goal?: string;
	label?: string;
	caseKey?: string;
	caseTitle?: string;
	ownerName?: string;
	running?: boolean;
	prs?: TrackedPR[];
	updatedAt?: string;
}

/** GET …/live and the same fields on a pull request's Ask thread. */
export interface LiveRun {
	sessionId?: string;
	running?: boolean;
	busy?: boolean;
	queueLen?: number;
	elapsed?: string;
	activity?: string;
	phases?: string;
	prompt?: string;
	liveText?: string;
	turns?: Turn[];
	runFiles?: SessionFile[];
}

/** One line of the audit log. */
export interface AuditRow {
	id: string;
	time: string;
	action: string;
	label: string;
	outcome: 'ok' | 'refused' | 'failed';
	actor: string;
	actorName?: string;
	project?: string;
	about?: string;
}

export interface AuditRecord extends AuditRow {
	role?: string;
	error?: string;
	sessionId?: string;
	details: { name: string; value: string }[];
	detailsCut?: boolean;
}

export interface AuditPage {
	rows: AuditRow[];
	next?: string;
	/** The server stopped before it had read everything that could match. */
	limited: boolean;
	reached?: string;
	unreadable: number;
	kinds: { key: string; label: string }[];
	people: { id: string; name: string }[];
}
