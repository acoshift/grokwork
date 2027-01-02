<script lang="ts">
	import { untrack } from 'svelte';
	import Btn from '../Btn.svelte';
	import { homeScreen } from '../files';
	import Icon from '../Icon.svelte';
	import Spinner from '../Spinner.svelte';
	import type { Kind } from './kind';
	import Picture from './Picture.svelte';
	import Text from './Text.svelte';
	import type { Bar } from './zoom.svelte';
	// What is in the file. It is made anew for each file, and keeps what it began with: the
	// page under it changes to the next file first.
	interface Props {
		kind: Kind;
		blob: Blob;
		src?: string;
		name: string;
		stage: HTMLElement;
		bar: Bar;
		cannot: (blob: Blob, why: string) => void;
		save: () => unknown;
	}
	let props: Props = $props();
	const { kind, blob, src, name, stage, bar, cannot, save } = untrack(() => ({ ...props }));
</script>

{#if kind.is === 'pdf'}
	{#await import('./Pdf.svelte')}<div class="mid"><Spinner size={26} /></div>
	{:then { default: Pdf }}<Pdf {blob} {name} {stage} {bar} onfail={(why) => cannot(blob, why)} />
	{:catch}<div class="mid"><p>The PDF reader could not be loaded. Reload the app and try again.</p></div>{/await}
{:else if (kind.is === 'image' || kind.is === 'svg') && src}
	<Picture {src} {name} {stage} {bar} onfail={() => cannot(blob, 'This picture can’t be shown here.')} />
{:else if kind.is === 'audio'}
	<div class="mid"><Icon name="play" size={40} /><audio {src} controls onerror={() => cannot(blob, 'This sound can’t be played here.')}></audio></div>
{:else if kind.is === 'video'}
	<!-- svelte-ignore a11y_media_has_caption -->
	<div class="mid film"><video {src} controls playsinline onerror={() => cannot(blob, 'This video can’t be played here.')}></video></div>
{:else if kind.is === 'empty'}
	<div class="mid"><p class="sec">This file is empty.</p></div>
{:else if kind.is === 'other'}
	<div class="mid">
		<Icon name="file" size={44} weight={1.3} />
		<p>{kind.why}</p>
		<Btn primary icon={homeScreen ? 'share' : 'download'} onclick={save}>{homeScreen ? 'Share or save' : 'Download'}</Btn>
	</div>
{:else}
	<Text {name} {blob} as={kind.is === 'markdown' || kind.is === 'table' ? kind.is : 'text'} />
{/if}

<style>
	.mid {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 16px;
		min-height: 100%;
		padding: 24px;
		text-align: center;
	}
	.film {
		padding: 0;
	}
	audio {
		width: min(420px, 100%);
	}
	video {
		max-width: 100%;
		max-height: 100%;
	}
</style>
