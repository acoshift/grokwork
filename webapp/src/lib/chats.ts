import type { ActiveRun, AgentChatRow, ProjectName } from './types';

/** A project on the phone's first page, with the viewer's own chat with its agent. */
export interface ProjectChat {
	project: ProjectName;
	/** Whether the viewer can use the agent there. */
	agent: boolean;
	chat?: AgentChatRow;
	/** The chat at work. Other people's are not sent. */
	busy?: ActiveRun;
	/** Runs in the project besides the viewer's own chat. */
	running: number;
}

/** The latest chat first, one at work before all, then the projects without one as
 * they come. */
export function projectChats(projects: ProjectName[], runs: ActiveRun[], chats: AgentChatRow[], can: (project: string) => boolean): ProjectChat[] {
	const order = (r: ProjectChat) => (r.busy ? '~' : (r.chat?.at ?? ''));
	return projects
		.map((project) => {
			const agent = can(project.name);
			const busy = agent ? runs.find((r) => r.project === project.name && r.sessionKind === 'project_agent') : undefined;
			return { project, agent, busy, chat: agent ? chats.find((c) => c.project === project.name) : undefined, running: (project.running ?? 0) - (busy ? 1 : 0) };
		})
		.toSorted((a, b) => (order(a) < order(b) ? 1 : order(a) > order(b) ? -1 : 0));
}
