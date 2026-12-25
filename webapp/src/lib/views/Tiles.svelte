<script module lang="ts">
	export interface Tile {
		label: string;
		value: string | number;
		href?: string;
		bad?: boolean;
	}
</script>

<script lang="ts">
	import { to } from '#lib/nav.ts';
	let { tiles }: { tiles: Tile[] } = $props();
</script>

<div class="tiles">
	{#each tiles as t (t.label)}
		<svelte:element this={t.href ? 'a' : 'div'} class="tile" href={t.href ? to(t.href) : undefined}>
			<strong class={['nums', { del: t.bad }]}>{t.value}</strong>
			<span>{t.label}</span>
		</svelte:element>
	{/each}
</div>

<style>
	.tiles {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
		gap: 10px;
	}
	.tile {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 13px 16px;
		border-radius: 18px;
		background: var(--cell);
		text-decoration: none;
	}
	strong {
		font-size: 24px;
		line-height: 30px;
		font-weight: 700;
	}
	span {
		font-size: 13px;
		color: var(--sec);
	}
	:global([data-ui='mac']) .tiles {
		gap: 0;
		border-block: 0.5px solid var(--line);
	}
	:global([data-ui='mac']) .tile {
		padding: 10px 16px 11px 0;
		border-radius: 0;
		background: none;
	}
	:global([data-ui='mac']) strong {
		font-size: 20px;
		line-height: 24px;
		font-weight: 600;
	}
	:global([data-ui='mac']) span {
		font-size: 11px;
	}
	@media (hover: hover) {
		a.tile:hover span {
			text-decoration: underline;
		}
	}
</style>
