<script lang="ts">
	import { fileURL, path } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import type { SessionFile } from '#lib/types.ts';
	import { Icon } from '#lib/ui/index.ts';
	let { id, files, from }: { id: string; files?: SessionFile[]; from: 'artifact' | 'run' | number } = $props();
	const url = (name: string) =>
		fileURL(from === 'artifact' ? path('sessions', id, 'artifacts', name) : from === 'run' ? path('sessions', id, 'run', 'files', name) : path('sessions', id, 'turns', from, 'files', name));
	// SVG is left out: it can carry script, so it only downloads.
	const isImage = (f: SessionFile) => /^image\/(png|jpeg|gif|webp|avif)$/.test(f.contentType ?? '');
</script>

{#if files?.length}
	<ul>
		{#each files as f (f.name)}
			<li>
				<a href={url(f.name)} download={f.name}>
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
