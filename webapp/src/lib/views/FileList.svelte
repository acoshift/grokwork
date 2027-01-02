<script module lang="ts">
	export interface ListedFile {
		/** The API path that serves it. */
		at: string;
		name: string;
		size?: number;
		contentType?: string;
		gone?: boolean;
	}
	// The lists of files on the page, so that the quick view of one file leads on to those
	// of the other turns or messages.
	const lists = new Set<{ el: HTMLElement; id: string; files: () => QuickFile[] }>();
</script>

<script lang="ts">
	import { fileURL } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import { Icon } from '#lib/ui/index.ts';
	import { quick, servedFile, type QuickFile } from '#lib/ui/quicklook.svelte.ts';
	interface Props {
		/** The session or conversation they belong to. */
		id: string;
		files: ListedFile[];
		/** Under a message's bubble, so on its side. */
		sent?: boolean;
	}
	let { id, files, sent }: Props = $props();
	const list = (el: HTMLElement) => {
		const mine = { el, id, files: () => files.filter((f) => !f.gone).map((f) => servedFile(f.at, f.name, f.size)) };
		lists.add(mine);
		return () => void lists.delete(mine);
	};
	function look(file: ListedFile) {
		const order = [...lists].filter((l) => l.id === id).sort((a, b) => (a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
		// The details beside a session list the same files again.
		const all = [...new Map(order.flatMap((l) => l.files()).map((f) => [f.url, f])).values()];
		void quick.look(all, all.findIndex((f) => f.url === fileURL(file.at)));
	}
	// SVG is left out: it is only ever shown in the quick view.
	const isImage = (f: ListedFile) => /^image\/(png|jpeg|gif|webp|avif)$/.test(f.contentType ?? '');
</script>

{#if files.length}
	<ul {@attach list} class={{ sent }}>
		{#each files as f (f.at)}
			<li>
				{#if f.gone}
					<div class="gone"><Icon name="file" size={15} /><span class="trunc">{f.name}</span><span class="sec">Not kept any more</span></div>
				{:else}<button type="button" onclick={() => look(f)}>
					{#if isImage(f)}<img src={fileURL(f.at)} alt="" loading="lazy" />{/if}
					<span class="line"><Icon name="file" size={15} /><span class="trunc">{f.name}</span><span class="sec">{bytes(f.size)}</span></span>
				</button>{/if}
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
	.sent {
		justify-content: flex-end;
	}
	li {
		max-width: min(260px, 100%);
	}
	button {
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 8px;
		max-width: 100%;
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
	.gone,
	.line {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
	}
	.gone {
		min-height: 44px;
		padding: 8px 0;
		color: var(--sec);
		font-size: 13px;
	}
</style>
