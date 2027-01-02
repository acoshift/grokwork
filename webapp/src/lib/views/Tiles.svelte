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
		grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
		gap: 18px 20px;
	}
	.tile {
		display: flex;
		flex-direction: column;
		text-decoration: none;
	}
	strong {
		font-size: 28px;
		line-height: 34px;
		font-weight: 700;
		letter-spacing: -0.02em;
	}
	span {
		font-size: 15px;
		line-height: 20px;
		color: var(--sec);
	}
	:global([data-ui='mac']) strong {
		font-size: 24px;
		line-height: 30px;
	}
	:global([data-ui='mac']) span {
		font-size: 13px;
		line-height: 18px;
	}
	@media (hover: hover) {
		a.tile:hover span {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
</style>
