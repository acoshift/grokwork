<script lang="ts">
	import Icon from './Icon.svelte';
	interface Props {
		label: string;
		value: string;
		/** Called a moment after typing stops, and at once on Return. */
		onsearch: (v: string) => void;
		autofocus?: boolean;
		wide?: boolean;
	}
	let { label, value, onsearch, autofocus, wide }: Props = $props();
	// svelte-ignore state_referenced_locally
	let text = $state(value);
	let timer: ReturnType<typeof setTimeout> | undefined;
	function later() {
		clearTimeout(timer);
		timer = setTimeout(now, 300);
	}
	function now() {
		clearTimeout(timer);
		if (text.trim() !== value) onsearch(text.trim());
	}
	$effect(() => () => clearTimeout(timer));
	function focus(node: HTMLInputElement) {
		if (autofocus) node.focus();
	}
</script>

<label class={['search', { wide }]}>
	<Icon name="search" size={15} weight={2} />
	<input type="search" enterkeyhint="search" autocomplete="off" aria-label={label} placeholder={label} bind:value={text} oninput={later} onkeydown={(ev) => ev.key === 'Enter' && !ev.isComposing && now()} {@attach focus} />
</label>

<style>
	.search {
		display: flex;
		align-items: center;
		gap: 7px;
		flex: 1 1 160px;
		min-width: 130px;
		height: 36px;
		padding: 0 12px;
		border-radius: 99px;
		background: var(--fill);
		color: var(--sec);
	}
	.wide {
		width: 100%;
		height: 44px;
	}
	input {
		flex: 1;
		min-width: 0;
		border: 0;
		outline: 0;
		background: none;
		font-size: 16px;
		color: var(--ink);
	}
	input::-webkit-search-decoration {
		display: none;
	}
	.search:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
	}
	:global([data-ui='mac']) .search {
		flex: 0 1 190px;
		height: 28px;
		padding: 0 8px;
		border-radius: 8px;
	}
	:global([data-ui='mac']) .search.wide {
		flex: 1;
		height: 32px;
	}
	:global([data-ui='mac']) input {
		font-size: 13px;
	}
</style>
