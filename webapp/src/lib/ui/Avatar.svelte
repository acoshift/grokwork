<script lang="ts">
	import { named } from '#lib/format.ts';
	import { shell } from './shell.svelte';

	// A person's picture, always beside their name, so it says nothing by itself. Without
	// one: a letter, or a person where only an ID is known. Grey, since color is a status.
	interface Props {
		id?: string;
		/** For comments on GitHub, where only this is known. */
		login?: string;
		name?: string;
		size?: number;
	}
	let { id, login, name, size = 32 }: Props = $props();

	const src = $derived(shell.picture(id, login));
	let broken = $state('');
	const letter = $derived(named(name, id) ? first(name!) : '');

	/** One letter as people see it: an emoji or a Thai letter is several characters. */
	function first(s: string) {
		const [one] = new Intl.Segmenter().segment(s.trim());
		return one?.segment.toLocaleUpperCase() ?? '';
	}
</script>

<span class="av" style:--s="{size}px" aria-hidden="true">
	{#if src && src !== broken}
		<img {src} alt="" width={size} height={size} draggable="false" onerror={() => (broken = src)} />
	{:else if shell.picturesComing}
		<!-- Grey for a moment, and not a letter that a picture takes the place of. -->
	{:else if letter}{letter}{:else}
		<svg viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="8.5" r="4.2" /><path d="M3.5 21c.6-5 4-7.3 8.5-7.3s7.9 2.3 8.5 7.3z" /></svg>
	{/if}
</span>

<style>
	.av {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		overflow: hidden;
		width: var(--s);
		height: var(--s);
		border-radius: 50%;
		background: light-dark(#e2e2e7, #3a3a3f);
		color: var(--ink);
		font-size: calc(var(--s) * 0.44);
		line-height: 1;
		font-weight: 600;
		user-select: none;
	}
	img {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}
	svg {
		width: 72%;
		height: 72%;
		opacity: 0.55;
	}
</style>
