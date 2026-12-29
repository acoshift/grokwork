/** Nothing more will happen to a check run, or to one check. */
export const checksEnded = (status?: string) => status !== 'queued' && status !== 'running';

/** "3m 20s", or nothing when it has not started. */
export function took(seconds?: number): string {
	if (!seconds) return '';
	const m = Math.floor(seconds / 60);
	return m ? `${m}m ${seconds % 60}s` : `${seconds}s`;
}
