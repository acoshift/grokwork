<script lang="ts">
	import { fileURL, getBlob, path } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import type { SessionFile } from '#lib/types.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { homeScreen, saveAs } from '#lib/ui/files.ts';
	import { Icon } from '#lib/ui/index.ts';
	let { id, files, from }: { id: string; files?: SessionFile[]; from: 'artifact' | 'run' | number } = $props();
	const at = (name: string) =>
		from === 'artifact' ? path('sessions', id, 'artifacts', name) : from === 'run' ? path('sessions', id, 'run', 'files', name) : path('sessions', id, 'turns', from, 'files', name);
	const url = (name: string) => fileURL(at(name));
	let busy = $state('');
	async function save(ev: MouseEvent, name: string) {
		if (!homeScreen) return;
		ev.preventDefault();
		if (busy) return;
		busy = name;
		await act(async () => saveAs(await getBlob(at(name)), name));
		busy = '';
	}
	// SVG is left out: it can carry script, so it only downloads.
	const isImage = (f: SessionFile) => /^image\/(png|jpeg|gif|webp|avif)$/.test(f.contentType ?? '');
</script>

{#if files?.length}
	<ul>
		{#each files as f (f.name)}
			<li>
				<a href={url(f.name)} download={f.name} aria-busy={busy === f.name} onclick={(ev) => save(ev, f.name)}>
					{#if isImage(f)}<img src={url(f.name)} alt={f.name} loading="lazy" />{/if}
					<span class="line"><Icon name="download" size={15} /><span class="trunc">{f.name}</span><span class="sec">{bytes(f.size)}</span></span>
				</a>
			</li>
		{/each}
	</ul>
{/if}

<style>
	ul {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		padding: 0;
		list-style: none;
	}
	li {
		max-width: 100%;
	}
	a {
		display: flex;
		flex-direction: column;
		gap: 8px;
		max-width: 260px;
		padding: 8px 12px;
		border-radius: 12px;
		background: var(--fill);
		font-size: 13px;
		text-decoration: none;
	}
	a[aria-busy='true'] {
		opacity: 0.5;
	}
	img {
		max-width: 100%;
		max-height: 180px;
		border-radius: 6px;
		object-fit: contain;
	}
	.line {
		display: flex;
		align-items: center;
		gap: 6px;
	}
</style>
