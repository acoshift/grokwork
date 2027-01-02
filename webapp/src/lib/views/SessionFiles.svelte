<script lang="ts">
	import { path } from '#lib/api.ts';
	import type { SessionFile } from '#lib/types.ts';
	import FileList from './FileList.svelte';
	let { id, files, from }: { id: string; files?: SessionFile[]; from: 'artifact' | 'run' | number } = $props();
	const at = (name: string) =>
		from === 'artifact' ? path('sessions', id, 'artifacts', name) : from === 'run' ? path('sessions', id, 'run', 'files', name) : path('sessions', id, 'turns', from, 'files', name);
</script>

<FileList {id} files={(files ?? []).map((f) => ({ ...f, at: at(f.name) }))} />
