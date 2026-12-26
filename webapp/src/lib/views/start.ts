import { page } from '$app/state';
import { post } from '#lib/api.ts';
import { open, sessionPath } from '#lib/nav.ts';
import type { StartResult } from '#lib/types.ts';

/** Starts or continues a session and goes to it. */
export async function start(path: string, body: Record<string, unknown>) {
	const project = page.params.project ?? '';
	const r = await post<StartResult>(path, body);
	await open(sessionPath(r.sessionId, project));
}

export const repoBody = (owner?: string, repo?: string) => (owner && repo ? { owner, repo } : {});
