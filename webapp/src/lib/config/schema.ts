import type { IconName } from '#lib/ui/icons.ts';

/** Settings are described as data: which stored value fills a field, and which
 * key the server reads it back from. */
export type Conf = Record<string, unknown>;

export interface FieldSpec {
	/** Key in the request body. */
	key: string;
	label: string;
	type?: 'text' | 'number' | 'toggle' | 'select' | 'area' | 'lines' | 'secret' | 'model';
	/** Reads the stored value. Defaults to the same key. */
	from?: (c: Conf) => unknown;
	options?: { value: string; label: string }[];
	/** For a model: what the empty choice is called. */
	unset?: string;
	help?: string;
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
	/** Sent along with the fields. */
	extra?: Conf;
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

export const TEMPLATES = opts(['investigator', 'Investigator'], ['operator', 'Operator'], ['builder', 'Builder'], ['approver', 'Approver'], ['admin', 'Project admin']);
export const DEPLOY_CAPS = opts(['', 'Anyone who can ship'], ['approve', 'Approvers'], ['adminProject', 'Project admins'], ['merge', 'People who can merge'], ['safeOps', 'Operators']);

const storage = (from: (k: string) => string): FieldSpec[] => [
	{ key: 'backend', label: 'Kind', type: 'select', from: get(from('backend')), options: opts(['', 'Not set'], ['gcs', 'Google Cloud Storage'], ['gdrive', 'Google Drive']) },
	{ key: 'gcsBucket', label: 'Bucket', from: get(from('bucket')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'prefix', label: 'Folder in the bucket', from: get(from('prefix')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'driveFolderId', label: 'Drive folder ID', from: get(from('folderId')), mono: true, when: (v) => v.backend === 'gdrive' },
	{ key: 'credentialsFile', label: 'Credentials file', from: get(from('credentialsFile')), mono: true, help: 'Path on the server. Empty uses the host’s own login.' }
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
					{ key: 'maxConcurrentRuns', label: 'Runs at once', type: 'number', help: '0 is no limit.' },
					{ key: 'maxConcurrentRunsUser', label: 'Runs at once per person', type: 'number', help: '0 is no limit.' }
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
				title: 'Models',
				foot: 'A session keeps the agent and model it began with. The project agent’s chat is the exception: it moves on its next message.',
				fields: [
					{ key: 'model', label: 'Tasks', type: 'model', unset: 'Not set', help: 'Required. New sessions run on this model unless a person picks another, and it decides whether they use Grok or Claude.' },
					{ key: 'reviewModel', label: 'Reviews', type: 'model' },
					{ key: 'askModel', label: 'Questions on a pull request', type: 'model' },
					{ key: 'projectAgentModel', label: 'Project agent', type: 'model' },
					{ key: 'summarizeModel', label: 'Session titles', type: 'model' },
					{ key: 'grokBin', label: 'Grok program', mono: true },
					{ key: 'claudeBin', label: 'Claude program', mono: true },
					{ key: 'claudeIncludeAnthropicEnv', label: 'Pass the server’s ANTHROPIC_ variables to Claude', type: 'toggle' }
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
			{ action: 'guild', title: 'Server', fields: [{ key: 'discordGuildId', label: 'Discord server ID', from: get('discordGuildID'), mono: true }] },
			{ action: 'pr-links', title: 'Pull request links', fields: [{ key: 'discordPRLink', label: 'Links in Discord open', type: 'select', options: opts(['github', 'GitHub'], ['web', 'Grok Work']) }] },
			{
				action: 'board',
				title: 'Ship board',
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
					{ key: 'autoFixCIMax', label: 'Tries per pull request', type: 'number', when: (v) => !!v.autoFixCI }
				]
			},
			{
				action: 'risky',
				title: 'Risky paths',
				foot: 'Changes to these files are called out when a run finishes.',
				fields: [
					{ key: 'useDefault', label: 'Use the standard list', type: 'toggle', from: get('riskyPathUseDefault') },
					{ key: 'globs', label: 'Paths, one per line', type: 'area', mono: true, from: get('riskyPathGlobs'), when: (v) => !v.useDefault }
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
					{ key: 'terminalSessionTTLDays', label: 'Remove a finished session after (days)', type: 'number', help: '0 keeps them.' },
					{ key: 'worktreeDir', label: 'Folder', mono: true, help: 'Path on the server. Empty uses the data folder.' }
				]
			}
		]
	},
	{ id: 'storage', title: 'Storage', icon: 'folder', forms: [{ action: 'storage', title: 'Files', foot: 'Projects use this unless they set their own.', fields: storage((k) => 'storage.' + k) }] },
	{
		id: 'access',
		title: 'API and MCP',
		icon: 'code',
		forms: [
			{ action: 'user-mcp', title: 'User MCP', foot: 'Lets people’s own agents act as them.', fields: [{ key: 'enabled', label: 'Allow user MCP', type: 'toggle', from: get('userMCPEnabled') }] },
			{ action: 'user-api', title: 'User API', foot: 'The iOS app needs this. This web app does not.', fields: [{ key: 'enabled', label: 'Allow the user API', type: 'toggle', from: get('userAPIEnabled') }] },
			{
				action: 'apns',
				title: 'iOS notifications',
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
			{ action: 'project-primary-branch', title: 'Main branch', fields: [{ key: 'primaryBranch', label: 'Branch', mono: true, placeholder: 'Found from the repository' }] },
			{ action: 'project-case-key', title: 'Case keys', foot: 'Cases already filed keep their keys.', fields: [{ key: 'caseKey', label: 'Prefix', mono: true, placeholder: 'From the project’s name' }] },
			{ action: 'project-disabled', title: 'Pause', foot: 'A disabled project starts no new work.', fields: [{ key: 'disabled', label: 'Disable this project', type: 'toggle' }] }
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
					{ key: 'safeTeamDefaultTemplate', label: 'They act as', type: 'select', options: TEMPLATES, when: (v) => !!v.safeTeamMode }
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
				fields: [{ key: 'repos', label: 'Repositories, one per line', type: 'lines', mono: true, placeholder: 'owner/name', from: (c) => ((c.githubRepos as { owner: string; repo: string }[] | null) ?? []).map((r) => `${r.owner}/${r.repo}`) }]
			},
			{
				action: 'project-cherry-pick-targets',
				title: 'Release branches',
				fields: [
					{ key: 'targets', label: 'Branches, one per line', type: 'lines', mono: true, from: get('cherryPickTargets') },
					{ key: 'forcePush', label: 'Move the branch to a commit instead of cherry-picking', type: 'toggle', from: get('forcePushTargets'), help: 'Force-pushes the branch.' }
				]
			},
			{
				action: 'project-fetch',
				title: 'Fetching',
				fields: [
					{ key: 'repoFetchIntervalMinutes', label: 'Fetch at most every (minutes)', type: 'number', help: '0 turns background fetches off.' },
					{ key: 'preferGrokOrigin', label: 'Fetch from Grok Origin first', type: 'toggle' },
					{ key: 'grokOriginRepo', label: 'Grok Origin repository', mono: true, when: (v) => !!v.preferGrokOrigin }
				]
			},
			{
				action: 'project-discord',
				title: 'Discord',
				fields: [
					{ key: 'channelId', label: 'Channel ID for new threads', from: get('discordChannelID'), mono: true },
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
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('linearAPIKeySet'), clear: 'clearApiKey' }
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
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('clickUpAPIKeySet'), clear: 'clearApiKey' }
				]
			},
			{
				action: 'project-figma',
				title: 'Figma',
				fields: [
					{ key: 'enabled', label: 'Use Figma', type: 'toggle', from: get('figmaEnabled') },
					{ key: 'accountLabel', label: 'Account', from: get('figmaAccountLabel') },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('figmaAPIKeySet'), clear: 'clearApiKey' }
				]
			},
			{
				action: 'project-agent-mcp',
				title: 'Tools while investigating',
				foot: 'Grok can’t allow one tool server alone. This also gives it every server in the host’s Grok settings, so turn it on for trusted teams only.',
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
					{ key: 'authToken', label: 'Auth token', type: 'secret', isSet: set('sentryAuthTokenSet'), clear: 'clearToken' }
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
					{ key: 'apiToken', label: 'API token', type: 'secret', isSet: set('deploysAPITokenSet'), clear: 'clearToken' }
				]
			}
		]
	},
	{ id: 'storage', title: 'Storage', icon: 'folder', forms: [{ action: 'project-storage', title: 'Files', extra: { action: 'save' }, fields: storage((k) => 'storage' + cap(k === 'folderId' ? 'driveFolderId' : k)) }] },
	{ id: 'sla', title: 'Case deadlines', icon: 'today', forms: [] },
	{ id: 'verify', title: 'Checks', icon: 'check', forms: [] },
	{ id: 'deploys', title: 'Deploys', icon: 'deploys', forms: [{ action: 'project-deploy-enabled', title: 'Deploys', fields: [{ key: 'enabled', label: 'Allow deploys', type: 'toggle', from: get('deployEnabled') }] }] },
	{ id: 'actions', title: 'Workflow rules', icon: 'play', forms: [] }
];
