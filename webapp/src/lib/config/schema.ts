import type { IconName } from '#lib/ui/icons.ts';

/** Settings are described as data: which stored value fills a field, and which
 * key the server reads it back from. */
export type Conf = Record<string, unknown>;

export interface FieldSpec {
	/** Key in the request body. */
	key: string;
	label: string;
	type?: 'text' | 'number' | 'toggle' | 'select' | 'area' | 'lines' | 'secret' | 'model' | 'models';
	/** Reads the stored value. Defaults to the same key. */
	from?: (c: Conf) => unknown;
	options?: { value: string; label: string }[];
	/** Choices that depend on the stored settings. */
	choices?: (c: Conf) => { value: string; label: string }[];
	/** For a model: what the empty choice is called. */
	unset?: string;
	/** For a model: offers Auto, which picks one for each session. */
	auto?: boolean;
	help?: string;
	/** Shown in place of help when it says something about the stored value. */
	hint?: (c: Conf) => string | undefined;
	/** For a number: what an empty field means. Without it the field can't be empty. */
	empty?: number | null;
	/** For a number: keeps two decimals, as for money. */
	decimals?: boolean;
	placeholder?: string;
	mono?: boolean;
	/** For a secret: whether one is stored, and the key that clears it. */
	isSet?: (c: Conf) => boolean;
	clear?: string;
	/** Shows the field only when this holds for the form's current values. */
	when?: (v: Record<string, string | boolean>) => boolean;
	/** Milliseconds on the server, minutes on the page. */
	minutes?: boolean;
}

export interface FormSpec {
	action: string;
	title: string;
	fields: FieldSpec[];
	foot?: string;
	/** Shows the form only for these stored settings. */
	when?: (c: Conf) => boolean;
	/** Sent along with the fields. */
	extra?: Conf;
	/** The last word on what is sent. Throws to refuse it. */
	body?: (b: Conf) => Conf;
}

export interface Pane {
	id: string;
	title: string;
	icon: IconName;
	forms: FormSpec[];
}

const get = (path: string) => (c: Conf) => path.split('.').reduce<unknown>((o, k) => (o as Conf | undefined)?.[k], c);
const set = (key: string) => (c: Conf) => !!get(key)(c);
const opts = (...pairs: [string, string][]) => pairs.map(([value, label]) => ({ value, label }));

const BACKUP = 'Used in this order for new work while the model above is over its limit or its provider is down. The Tasks models come last.';
const isAuto = (v: Record<string, string | boolean>) => v.model === 'auto';

export const TEMPLATES = opts(['investigator', 'Investigator'], ['operator', 'Operator'], ['builder', 'Builder'], ['approver', 'Approver'], ['admin', 'Project admin']);
export const DEPLOY_CAPS = opts(['', 'Anyone who can ship'], ['approve', 'Approvers'], ['adminProject', 'Project admins'], ['merge', 'People who can merge'], ['safeOps', 'Operators']);

/** The project's roles, its own ones too. */
export const roles = (c: Conf) => {
	const access = c.access as { templates?: { name: string }[] } | undefined;
	return (access?.templates ?? []).map((t) => ({ value: t.name, label: TEMPLATES.find((x) => x.value === t.name)?.label ?? t.name }));
};
const env = (key: string) => (c: Conf) => (c[key] ? `Without a stored one, ${c[key]} on the server is used.` : undefined);

const storage = (from: (k: string) => string): FieldSpec[] => [
	{ key: 'backend', label: 'Kind', type: 'select', from: get(from('backend')), options: opts(['', 'Not set'], ['gcs', 'Google Cloud Storage'], ['gdrive', 'Google Drive']) },
	{ key: 'gcsBucket', label: 'Bucket', from: get(from('bucket')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'prefix', label: 'Folder in the bucket', from: get(from('prefix')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'driveFolderId', label: 'Drive folder ID or address', from: get(from('folderId')), mono: true, when: (v) => v.backend === 'gdrive' },
	{ key: 'credentialsFile', label: 'Credentials file', from: get(from('credentialsFile')), mono: true, help: 'Path on the server. Google Drive needs one, unless the global storage has it. Empty uses the host’s own login for a bucket.' }
];
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const GLOBAL: Pane[] = [
	{
		id: 'general',
		title: 'General',
		icon: 'config',
		forms: [
			{
				action: 'run',
				title: 'Runs',
				fields: [
					{ key: 'maxTurns', label: 'Turns per run', type: 'number' },
					{ key: 'timeoutMs', label: 'Time limit (minutes)', type: 'number', minutes: true },
					{ key: 'maxConcurrentRuns', label: 'Runs at once', type: 'number', empty: 0, help: '0 or empty is no limit.' },
					{ key: 'maxConcurrentRunsUser', label: 'Runs at once per person', type: 'number', empty: 0, help: '0 or empty is no limit.' }
				]
			},
			{ action: 'resume', title: 'Restarts', fields: [{ key: 'enabled', label: 'Resume runs that a restart cut off', type: 'toggle', from: get('resumeActiveRuns') }] },
			{
				action: 'notify',
				title: 'Notifications',
				fields: [
					{ key: 'notifyOnDone', label: 'Tell people when a run finishes', type: 'select', options: opts(['never', 'Never'], ['errors', 'Only when it fails'], ['long_only', 'Only after a long run'], ['always', 'Always']) },
					{ key: 'notifyOnDoneLongMs', label: 'A long run is over (minutes)', type: 'number', minutes: true, when: (v) => v.notifyOnDone === 'long_only' }
				]
			}
		]
	},
	{
		id: 'models',
		title: 'Agent and models',
		icon: 'agent',
		forms: [
			{
				action: 'agent',
				// The fields for Auto are hidden while it is off, and then stay as stored.
				body: (b) => (b.model === 'auto' ? b : Object.fromEntries(Object.entries(b).filter(([k]) => !k.startsWith('auto')))),
				title: 'Models',
				foot: 'A session keeps the agent and model it began with. The project agent’s chat is the exception: it moves on its next message.',
				fields: [
					{ key: 'model', label: 'Tasks', type: 'model', unset: 'Not set', auto: true, help: 'Required. New sessions run on this model unless a person picks another, and it decides whether they use Grok, Claude, or Gemini. Auto picks a model for each session, by how hard the task is and how much of each plan is left.' },
					{ key: 'autoStandard', label: 'Auto: standard tasks', type: 'models', from: get('autoModel.standard'), when: isAuto, help: 'Required. The first model whose plan has room is used. Work that Auto doesn’t judge, such as reviews with no model of their own, uses the first one.' },
					{ key: 'autoLight', label: 'Auto: light tasks', type: 'models', from: get('autoModel.light'), when: isAuto, help: 'Questions and small, obvious changes. Empty uses the standard models.' },
					{ key: 'autoHard', label: 'Auto: hard tasks', type: 'models', from: get('autoModel.hard'), when: isAuto, help: 'Unclear causes, design, security, races, data migrations. Empty uses the standard models.' },
					{ key: 'autoClassifierModel', label: 'Auto: model that judges the task', type: 'model', from: get('autoModel.classifierModel'), when: isAuto, help: 'A small, fast one is enough. Default is the session titles model, then the first standard model, which are also its backups. If none answers, the task counts as standard.' },
					{ key: 'autoMaxUsedPercent', label: 'Auto: pass over a plan that is this full (%)', type: 'number', from: get('autoModel.maxUsedPercent'), when: isAuto, help: 'If every plan is fuller, the one with the most left is used. Auto never goes past 100%, even if the plan can go on for extra money. It uses a Gemini model only while the Antigravity CLI reports plan limits.' },
					{ key: 'quickReviewModel', label: 'Quick reviews', type: 'model', unset: 'Off', help: 'Looks at every pull request in projects that turn quick reviews on. Choose a small, fast, cheap one: it runs again on each new commit.' },
					{ key: 'quickReviewBackupModels', label: 'Quick reviews: backup', type: 'models', help: 'Used in this order while the model above is over its limit or its provider is down. The Tasks models are never used.' },
					{ key: 'reviewModel', label: 'Deep reviews', type: 'model', help: 'Reviews that a person starts, for code that must not go wrong. Choose a strong model with high effort.' },
					{ key: 'reviewBackupModels', label: 'Deep reviews: backup', type: 'models', help: BACKUP },
					{ key: 'askModel', label: 'Questions on a pull request', type: 'model' },
					{ key: 'askBackupModels', label: 'Questions on a pull request: backup', type: 'models', help: `${BACKUP} The review models come before those.` },
					{ key: 'projectAgentModel', label: 'Project agent', type: 'model', hint: (c) => (String(c.projectAgentRuns ?? '').startsWith('grok') ? 'Chats run on Grok now. Grok can’t attach one tool server alone, so a chat also reaches every server in the host’s Grok login. A Claude model keeps chats to Grok Work’s own tools.' : undefined) },
					{
						key: 'projectAgentCompactTokens',
						label: 'Project agent: summarize a chat',
						type: 'select',
						options: opts(['0', 'Only when it is almost full'], ['100000', 'At about 100,000 tokens'], ['200000', 'At about 200,000 tokens'], ['300000', 'At about 300,000 tokens'], ['500000', 'At about 500,000 tokens']),
						help: 'The agent reads the whole chat again for every message, so a long one uses more of the plan. At this size a short summary replaces the older messages, and the agent can forget details. The page still shows all of them, with a line where it happened. For chats on Claude only.'
					},
					{ key: 'summarizeModel', label: 'Session titles', type: 'model' },
					{ key: 'summarizeBackupModels', label: 'Session titles: backup', type: 'models', help: BACKUP },
					{ key: 'grokBin', label: 'Grok program', mono: true },
					{ key: 'claudeBin', label: 'Claude program', mono: true },
					{ key: 'agyBin', label: 'Gemini program', mono: true, help: 'The Antigravity CLI, agy. It uses the account and plan it is signed in to on this server, and everyone here shares them.' }
				]
			}
		]
	},
	{ id: 'prices', title: 'Model prices', icon: 'spend', forms: [] },
	{
		id: 'discord',
		title: 'Discord',
		icon: 'sessions',
		forms: [
			{ action: 'guild', title: 'Server', fields: [{ key: 'discordGuildId', label: 'Discord server ID', from: get('discordGuildID'), mono: true, help: 'Used by projects that don’t set their own.' }] },
			{ action: 'pr-links', title: 'Pull request links', fields: [{ key: 'discordPRLink', label: 'Links in Discord open', type: 'select', options: opts(['github', 'GitHub'], ['web', 'Grok Work']), hint: (c) => (c.webPublicBaseURL ? `Links here start with ${c.webPublicBaseURL}.` : 'Links open GitHub until webPublicBaseURL is set in config.json.') }] },
			{
				action: 'board',
				title: 'Activity board',
				foot: 'What @Grok /board shows in Discord.',
				fields: [
					{ key: 'boardStaleDays', label: 'Stale after (days)', type: 'number' },
					{ key: 'boardDigestChannel', label: 'Channel ID for the daily digest', mono: true, help: 'Empty sends no digest.' }
				]
			}
		]
	},
	{
		id: 'ci',
		title: 'CI and safety',
		icon: 'reviews',
		forms: [
			{
				action: 'ci',
				title: 'Failing checks',
				fields: [
					{ key: 'autoFixCI', label: 'Start a fix when checks fail', type: 'toggle' },
					{ key: 'autoFixCIMax', label: 'Tries per session', type: 'number', when: (v) => !!v.autoFixCI }
				]
			},
			{
				action: 'checks',
				title: 'Checks on this server',
				foot: 'For the projects that run their checks here. Checks run with low priority, so other work on this machine goes first.',
				fields: [
					{ key: 'paused', label: 'Pause checks', type: 'toggle', from: get('checks.paused'), help: 'Checks that run now go on. New ones wait.' },
					{ key: 'maxParallel', label: 'Checks at once', type: 'number', from: get('checks.maxParallel') },
					{ key: 'cpus', label: 'Processor cores for all of them', type: 'number', from: get('checks.cpus'), help: 'Go builds keep to it. Other tools can read their share from GW_CPUS.' },
					{ key: 'cacheMaxGB', label: 'Largest build cache (GB)', type: 'number', from: get('checks.cacheMaxGB') },
					{ key: 'minFreeGB', label: 'Start none below this much free disk space (GB)', type: 'number', from: get('checks.minFreeGB') }
				]
			},
			{
				action: 'risky',
				title: 'Risky paths',
				foot: 'Changes to these files are called out when a run finishes.',
				fields: [
					{ key: 'useDefault', label: 'Use the standard list', type: 'toggle', from: get('riskyPathUseDefault') },
					{ key: 'globs', label: 'Paths, one per line', type: 'area', mono: true, from: get('riskyPathGlobs'), when: (v) => !v.useDefault, help: '* and ** work. A line that starts with # is a note. An empty list calls out nothing.' }
				]
			}
		]
	},
	{
		id: 'worktrees',
		title: 'Worktrees',
		icon: 'worktrees',
		forms: [
			{
				action: 'worktrees',
				title: 'Clean-up',
				fields: [
					{ key: 'worktreeIdleTTLDays', label: 'Remove an idle worktree after (days)', type: 'number', help: '0 keeps them.' },
					{ key: 'terminalSessionTTLDays', label: 'Remove a finished session after (days)', type: 'number', help: '0 keeps them. Its uploaded files go too. The record of its turns stays.' },
					{ key: 'worktreeDir', label: 'Folder', mono: true, hint: (c) => `Path on the server. Empty uses the data folder. New worktrees go in ${c.worktreesRoot}.` }
				]
			}
		]
	},
	{
		id: 'deploys',
		title: 'Deploys',
		icon: 'deploys',
		forms: [
			{
				action: 'deploys',
				title: 'Programs for deploys',
				foot: 'For the deploys of every project, from the next one on. Agents and checks don’t use them.',
				fields: [
					{ key: 'path', label: 'Folders with extra programs, one per line', type: 'lines', mono: true, from: get('deployPath'), placeholder: '/Users/me/google-cloud-sdk/bin', help: 'Full paths on the server. Grok Work looks here for programs that it doesn’t find elsewhere, such as gcloud. A PATH variable in an environment’s settings replaces this.' }
				]
			}
		]
	},
	{ id: 'storage', title: 'Storage', icon: 'folder', forms: [{ action: 'storage', title: 'Files', foot: 'Projects use this, each in its own folder, unless they set their own.', fields: storage((k) => 'storage.' + k),
				// Without a kind the server guesses one from what is left in the other fields.
				body: (b) => (b.backend ? b : { backend: '', gcsBucket: '', prefix: '', driveFolderId: '', credentialsFile: '' }) }] },
	{
		id: 'access',
		title: 'API and MCP',
		icon: 'code',
		forms: [
			{ action: 'user-mcp', title: 'User MCP', foot: 'Lets people’s own agents act as them.', fields: [{ key: 'enabled', label: 'Allow user MCP', type: 'toggle', from: get('userMCPEnabled') }] },
			{ action: 'user-api', title: 'User API', foot: 'For the old iOS app, which is no longer developed, and other clients. This web app does not need it.', fields: [{ key: 'enabled', label: 'Allow the user API', type: 'toggle', from: get('userAPIEnabled') }] },
			{
				action: 'apns',
				title: 'iOS app notifications (deprecated)',
				foot: 'Only for the old iOS app. It needs a paid Apple Developer account.',
				fields: [
					{ key: 'enabled', label: 'Send push notifications', type: 'toggle', from: get('apns.enabled') },
					{ key: 'teamId', label: 'Team ID', from: get('apns.teamId'), mono: true },
					{ key: 'keyId', label: 'Key ID', from: get('apns.keyId'), mono: true },
					{ key: 'bundleId', label: 'Bundle ID', from: get('apns.bundleId'), mono: true },
					{ key: 'keyFile', label: 'Key file', type: 'secret', isSet: set('apns.keyFileSet'), mono: true, help: 'Path on the server.' },
					{ key: 'sandbox', label: 'Use Apple’s sandbox', type: 'toggle', from: get('apns.sandbox') }
				]
			}
		]
	},
	{ id: 'skills', title: 'Skills', icon: 'bolt', forms: [] },
	{ id: 'projects', title: 'Projects', icon: 'projects', forms: [] }
];

export const PROJECT: Pane[] = [
	{
		id: 'general',
		title: 'General',
		icon: 'config',
		forms: [
			{
				action: 'project-mode',
				title: 'New sessions',
				fields: [{ key: 'defaultMode', label: 'Start in', type: 'select', options: opts(['', 'Standard'], ['fix', 'Fix'], ['investigate', 'Investigate'], ['explain', 'Explain'], ['case', 'Case']) }]
			},
			{ action: 'project-ship', title: 'Shipping', foot: 'With this on, finished work goes straight to the main branch without a pull request.', fields: [{ key: 'directToPrimary', label: 'Ship without pull requests', type: 'toggle' }] },
			{
				action: 'project-quick-review',
				title: 'Quick review',
				foot: 'A small model reads the changes of every open pull request, again on each new commit. It also says if a person has to read the change before it is merged. The result is information in Grok Work only: it is not posted on GitHub, blocks nothing, and merges nothing.',
				fields: [
					{ key: 'enabled', label: 'Look at every pull request', type: 'toggle', from: get('quickReview'), hint: (c) => (c.quickReviewModelSet ? undefined : 'First choose a model for quick reviews in Settings, under Agent and models.') },
					{ key: 'sensitivePaths', label: 'Sensitive paths, one per line', type: 'lines', mono: true, from: get('sensitivePaths'), placeholder: '**/payment/**', help: 'Code that must not go wrong, such as money paths. A change there always needs a review. Sign-in, money, database, and deploy files count without being listed. * and ** work.' }
				]
			},
			{ action: 'project-merge', title: 'Merge queue', foot: 'Merges into the same branch always go one at a time. With this on, each one is first brought up to date with that branch and its checks run again. Safer, but every merge waits for a full run.', fields: [{ key: 'retestBeforeMerge', label: 'Test again before each merge', type: 'toggle' }] },
			{ action: 'project-primary-branch', title: 'Main branch', foot: 'New worktrees, commits, and deploys start from it. Every repository in the project needs a branch with this name.', fields: [{ key: 'primaryBranch', label: 'Branch', mono: true, placeholder: 'Found from the repository', hint: (c) => (c.primaryBranchInvalid ? 'The stored name is not valid, so it is ignored.' : undefined) }] },
			{ action: 'project-case-key', title: 'Case keys', foot: 'Cases already filed keep their keys.', fields: [{ key: 'caseKey', label: 'Prefix', mono: true, placeholder: 'From the project’s name', help: 'Up to 10 letters and digits, starting with a letter.' }] },
			{
				action: 'project-spend-limit',
				title: 'Spending limit',
				foot: 'For everything agents do in this project. Costs use the prices in Settings, under Model prices. Runs on a model with no price can’t be counted. Admins are told at 80% and at 100%.',
				fields: [
					{ key: 'monthlyUsd', label: 'Limit per month, in dollars', type: 'number', empty: null, decimals: true, from: get('spendLimitUsd'), placeholder: 'No limit', help: 'Leave empty for no limit. A month starts on the 1st, UTC time.' },
					{ key: 'atLimit', label: 'At the limit', type: 'select', from: get('spendLimitAction'), options: opts(['warn', 'Only warn'], ['stop', 'Stop new work']), when: (v) => !!String(v.monthlyUsd).trim(), help: 'Stop refuses new sessions, messages to agents, reviews, and automatic work. Work that is already running goes on, so the total can end a little over the limit.' }
				]
			},
			{ action: 'project-memory', title: 'Memory', foot: 'Notes that agents keep for later sessions. Turning this off keeps the notes but hides them from agents.', fields: [{ key: 'enabled', label: 'Let agents use project memory', type: 'toggle', from: get('memoryEnabled') }] },
			{ action: 'project-disabled', title: 'Background work', foot: 'For a project that is not in use. Sessions, deploys, and fetching by hand still work.', fields: [{ key: 'disabled', label: 'Stop background fetches and pull request updates', type: 'toggle' }] }
		]
	},
	{
		id: 'people',
		title: 'People',
		icon: 'account',
		forms: [
			{
				action: 'project-safe-team',
				title: 'Members with no role',
				foot: 'With this off, a member whose role is not set can ship.',
				fields: [
					{ key: 'safeTeamMode', label: 'Limit members who have no role', type: 'toggle' },
					{ key: 'safeTeamDefaultTemplate', label: 'They act as', type: 'select', choices: roles, when: (v) => !!v.safeTeamMode }
				]
			}
		]
	},
	{
		id: 'repo',
		title: 'Repository',
		icon: 'worktrees',
		forms: [
			{
				action: 'project-github',
				title: 'GitHub',
				fields: [{ key: 'repos', label: 'Repositories, one per line', type: 'lines', mono: true, placeholder: 'owner/name', help: 'Leave empty to use the GitHub repository of the project folder, or of each repository directly inside it.', from: (c) => ((c.githubRepos as { owner: string; repo: string }[] | null) ?? []).map((r) => `${r.owner}/${r.repo}`) }]
			},
			{
				action: 'project-cherry-pick-targets',
				title: 'Release branches',
				fields: [
					{ key: 'targets', label: 'Branches, one per line', type: 'lines', mono: true, from: get('cherryPickTargetsText'), hint: (c) => (c.cherryPickTargetsInvalid ? 'One or more of these names are not valid, so they are ignored.' : 'Up to 8. The main branch can’t be one.') },
					{ key: 'forcePush', label: 'Move the branch to a commit instead of cherry-picking', type: 'toggle', from: get('forcePushTargets'), help: 'Force-pushes the branch.' }
				]
			},
			{
				action: 'project-fetch',
				title: 'Fetching',
				fields: [
					{ key: 'repoFetchIntervalMinutes', label: 'Fetch at most every (minutes)', type: 'number', help: '0 turns background fetches off.' },
					{ key: 'preferGrokOrigin', label: 'Fetch from Grok Origin first', type: 'toggle', help: 'Does nothing until its repository is set. Commits, new worktrees, and deploys then show what that mirror has.' },
					{ key: 'grokOriginRepo', label: 'Grok Origin repository', mono: true, placeholder: 'owner/name', help: 'Also used when GitHub limits fetches. Empty never reads Grok Origin.' }
				]
			},
			{
				action: 'project-discord',
				title: 'Discord',
				fields: [
					{ key: 'channelId', label: 'Channel for new threads', type: 'select', from: get('discordChannelID'), choices: (c) => [{ value: '', label: 'Automatic' }, ...((c.channels as { channelId: string }[] | null) ?? []).map((x) => ({ value: x.channelId, label: x.channelId }))] },
					{ key: 'guildId', label: 'Server ID', from: get('discordGuildID'), mono: true, placeholder: 'Same as the global one' }
				]
			}
		]
	},
	{
		id: 'integrations',
		title: 'Integrations',
		icon: 'linear',
		forms: [
			{
				action: 'project-linear',
				title: 'Linear',
				fields: [
					{ key: 'enabled', label: 'Use Linear', type: 'toggle', from: get('linearEnabled') },
					{ key: 'teamKey', label: 'Team key', from: get('linearTeamKey'), mono: true },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('linearAPIKeySet'), clear: 'clearApiKey', hint: env('linearEnvHint') }
				]
			},
			{
				action: 'project-clickup',
				title: 'ClickUp',
				fields: [
					{ key: 'enabled', label: 'Use ClickUp', type: 'toggle', from: get('clickUpEnabled') },
					{ key: 'workspaceId', label: 'Workspace ID', from: get('clickUpWorkspaceId'), mono: true },
					{ key: 'listId', label: 'List ID', from: get('clickUpListId'), mono: true },
					{ key: 'customIdPrefix', label: 'Custom ID prefix', from: get('clickUpCustomIdPrefix'), mono: true },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('clickUpAPIKeySet'), clear: 'clearApiKey', hint: env('clickUpEnvHint') }
				]
			},
			{
				action: 'project-figma',
				title: 'Figma',
				fields: [
					{ key: 'enabled', label: 'Use Figma', type: 'toggle', from: get('figmaEnabled') },
					{ key: 'accountLabel', label: 'Account', from: get('figmaAccountLabel') },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('figmaAPIKeySet'), clear: 'clearApiKey', hint: env('figmaEnvHint') }
				]
			},
			{
				action: 'project-claude',
				title: 'Claude account',
				foot: 'Claude runs in this project use this account. Without a token they use the one signed in on the server.',
				fields: [{ key: 'token', label: 'Token', type: 'secret', isSet: set('claudeTokenSet'), clear: 'clearToken', help: 'Sign in to the account and run “claude setup-token”. The token lasts one year.' }]
			},
			{
				action: 'project-repo-worktrees',
				title: 'Several repositories',
				foot: 'Each session gets its own worktree in every repository it changes. Now sessions share this folder. Members can then also read the files in it that are in no repository. A session that is already open starts a new conversation.',
				when: (c) => c.repoFolder === true,
				fields: [{ key: 'enabled', label: 'Give sessions their own worktrees', type: 'toggle', from: get('repoWorktrees') }]
			},
			{
				action: 'project-agent-mcp',
				title: 'Tools while investigating',
				foot: 'Grok can’t allow one tool server alone. This also gives it every server in the host’s Grok settings, so turn it on for trusted teams only. It has no effect for people whose role has no commands on this server, such as Operators.',
				fields: [{ key: 'enabled', label: 'Give Grok its tools when it only investigates', type: 'toggle', from: get('agentMCPAlways') }]
			}
		]
	},
	{
		id: 'errors',
		title: 'Error sources',
		icon: 'warn',
		forms: [
			{
				action: 'project-errors-gcp',
				title: 'Google Cloud',
				fields: [
					{ key: 'enabled', label: 'Read errors from Google Cloud', type: 'toggle', from: get('gcpErrorsEnabled') },
					{ key: 'projectId', label: 'Project ID', from: get('gcpProjectId'), mono: true },
					{ key: 'projectNumber', label: 'Project number', from: get('gcpProjectNumber'), mono: true },
					{ key: 'service', label: 'Service', from: get('gcpService'), mono: true, placeholder: 'All services' },
					{ key: 'credentialsFile', label: 'Credentials file', from: get('gcpCredentialsFile'), mono: true, help: 'Path on the server.' }
				]
			},
			{
				action: 'project-errors-sentry',
				title: 'Sentry',
				fields: [
					{ key: 'enabled', label: 'Read errors from Sentry', type: 'toggle', from: get('sentryEnabled') },
					{ key: 'org', label: 'Organization', from: get('sentryOrg'), mono: true },
					{ key: 'sentryProject', label: 'Project', mono: true },
					{ key: 'baseURL', label: 'Address', from: get('sentryBaseURL'), mono: true, placeholder: 'https://sentry.io' },
					{ key: 'authToken', label: 'Auth token', type: 'secret', isSet: set('sentryAuthTokenSet'), clear: 'clearToken', hint: env('sentryEnvHint') }
				]
			},
			{
				action: 'project-errors-deploys',
				title: 'deploys.app',
				fields: [
					{ key: 'enabled', label: 'Read errors from deploys.app', type: 'toggle', from: get('deploysErrorsEnabled') },
					{ key: 'deploysProject', label: 'Project', from: get('deploysErrorsProject'), mono: true },
					{ key: 'location', label: 'Location', from: get('deploysErrorsLocation'), mono: true },
					{ key: 'deployment', label: 'Deployment', from: get('deploysErrorsDeployment'), mono: true },
					{ key: 'apiToken', label: 'API token', type: 'secret', isSet: set('deploysAPITokenSet'), clear: 'clearToken', hint: env('deploysEnvHint') }
				]
			},
			{
				action: 'project-errors-watch',
				title: 'Error watch',
				foot: 'Looks for new errors every 10 minutes, and more often for an hour after a deploy. Each new one gets an investigation that only reads, and the cause goes to your inbox, and to the people whose pull requests were in the deploy before it. It runs with the access of the person who saved this last. Errors that are there already are not new.',
				fields: [
					{
						key: 'enabled',
						label: 'Investigate new errors',
						type: 'toggle',
						from: get('errorWatchEnabled'),
						hint: (c) => (c.errorWatchStopped ? `Turned off by Grok Work: ${c.errorWatchStopped}.` : c.errorWatchOwner ? `Runs with the access of ${c.errorWatchOwner}.` : undefined)
					},
					{ key: 'dailyLimit', label: 'Investigations in 24 hours, at most', type: 'number', from: get('errorWatchLimit') }
				]
			}
		]
	},
	{ id: 'storage', title: 'Storage', icon: 'folder', forms: [{ action: 'project-storage', title: 'Files', extra: { action: 'save' },
				body: (b) => {
					if (!b.backend) throw new Error('Choose a kind. To drop this project’s own storage, use the buttons below.');
					return b;
				}, fields: storage((k) => 'storage' + cap(k === 'folderId' ? 'driveFolderId' : k)) }] },
	{ id: 'sla', title: 'Case deadlines', icon: 'today', forms: [] },
	{
		id: 'checks',
		title: 'Checks',
		icon: 'check',
		forms: [
			{
				action: 'project-checks',
				title: 'Pull requests',
				foot: 'Runs the checks below on this server, for each new commit of a pull request. Without reporting, results show only in Grok Work and block nothing. Checks run the code of the pull request on this server with Grok Work’s own user, so turn it on only where you trust everyone who can push. Pull requests from forks never run.',
				fields: [
					{ key: 'enabled', label: 'Run checks for pull requests', type: 'toggle', from: get('checksEnabled') },
					{ key: 'report', label: 'Report results to GitHub', type: 'toggle', from: get('checksReport'), when: (v) => !!v.enabled, help: 'Ready to merge and the merge queue then wait for them. To block merging on GitHub too, require the status “grokwork” in the branch’s protection rules.' }
				]
			}
		]
	},
	{ id: 'secrets', title: 'Secrets', icon: 'lock', forms: [] },
	{ id: 'deploys', title: 'Deploys', icon: 'deploys', forms: [{ action: 'project-deploy-enabled', title: 'Deploys', fields: [{ key: 'enabled', label: 'Allow deploys', type: 'toggle', from: get('deployEnabled') }] }] },
	{ id: 'actions', title: 'Workflow rules', icon: 'play', forms: [] }
];
