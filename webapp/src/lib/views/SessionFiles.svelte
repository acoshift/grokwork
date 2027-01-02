<script module lang="ts">
	// The lists of files on the page, so that the quick view of one file leads on to those
	// of the other turns.
	const lists = new Set<{ el: HTMLElement; id: string; files: () => QuickFile[] }>();
</script>

<script lang="ts">
	import { fileURL, path } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import type { SessionFile } from '#lib/types.ts';
	import { Icon } from '#lib/ui/index.ts';
	import { quick, servedFile, type QuickFile } from '#lib/ui/quicklook.svelte.ts';
	let { id, files, from }: { id: string; files?: SessionFile[]; from: 'artifact' | 'run' | number } = $props();
	const at = (name: string) =>
		from === 'artifact' ? path('sessions', id, 'artifacts', name) : from === 'run' ? path('sessions', id, 'run', 'files', name) : path('sessions', id, 'turns', from, 'files', name);
	const url = (name: string) => fileURL(at(name));
	const list = (el: HTMLElement) => {
		const mine = { el, id, files: () => (files ?? []).map((f) => servedFile(at(f.name), f.name, f.size)) };
		lists.add(mine);
		return () => void lists.delete(mine);
	};
	function look(name: string) {
		const order = [...lists].filter((l) => l.id === id).sort((a, b) => (a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
		// The details beside a session list the same files again.
		const all = [...new Map(order.flatMap((l) => l.files()).map((f) => [f.url, f])).values()];
		void quick.look(all, all.findIndex((f) => f.url === url(name)));
	}
	// SVG is left out: it is only ever shown in the quick view.
	const isImage = (f: SessionFile) => /^image\/(png|jpeg|gif|webp|avif)$/.test(f.contentType ?? '');
</script>

{#if files?.length}
	<ul {@attach list}>
		{#each files as f (f.name)}
			<li>
				<button type="button" onclick={() => look(f.name)}>
					{#if isImage(f)}<img src={url(f.name)} alt="" loading="lazy" />{/if}
					<span class="line"><Icon name="file" size={15} /><span class="trunc">{f.name}</span><span class="sec">{bytes(f.size)}</span></span>
				</button>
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
	button {
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 8px;
		max-width: min(260px, 100%);
		min-height: 44px;
		padding: 8px 12px;
		border: 0;
		border-radius: 12px;
		background: var(--fill);
		font-size: 13px;
		text-align: left;
	}
	.sec {
		flex: none;
	}
	:global([data-ui='mac']) button {
		min-height: 32px;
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
		min-width: 0;
	}
</style>
