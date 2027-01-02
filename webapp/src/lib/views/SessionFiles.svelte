<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import type { SessionFile } from '#lib/types.ts';
	import FileList from './FileList.svelte';
	interface Props {
		id: string;
		files?: SessionFile[];
		from: 'artifact' | 'run' | number;
		/** Where they are served, for a chat, whose id the app does not know. */
		base?: string;
		/** With from="run": tells a run from the next one, whose file can have the same name. */
		run?: number;
		/** As in FileList. */
		sent?: boolean;
	}
	let { id, files, from, base = path('sessions', id), run, sent }: Props = $props();
	const at = (name: string) =>
		base + (from === 'artifact' ? path('artifacts', name) : from === 'run' ? withQuery(path('run', 'files', name), { run }) : path('turns', from, 'files', name));
</script>

<FileList {id} {sent} files={(files ?? []).map((f) => ({ ...f, at: at(f.name) }))} />
