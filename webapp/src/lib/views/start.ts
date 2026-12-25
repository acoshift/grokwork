import { post } from '#lib/api.ts';
import { open } from '#lib/nav.ts';
import type { StartResult } from '#lib/types.ts';

/** Starts or continues a session and goes to it. */
export async function start(path: string, body: Record<string, unknown>) {
	const r = await post<StartResult>(path, body);
	await open(`/sessions/${r.sessionId}`);
}

export const repoBody = (owner?: string, repo?: string) => (owner && repo ? { owner, repo } : {});
