/** Which of the three designs this window gets. */
export type UI = 'phone' | 'pad' | 'mac';

const NARROW = '(max-width: 699px)';

// iPadOS says it is a Mac, but no Mac has a touch screen. Other tablets give
// themselves away by having no fine main pointer; a touch laptop does have one.
function isTablet(): boolean {
	if (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1) return true;
	return matchMedia('(pointer: coarse)').matches;
}

function detect(): UI {
	// A narrow window has room for one column whatever the machine, and a phone
	// on its side is wide but too short for the tablet's panes.
	if (matchMedia(NARROW).matches) return 'phone';
	if (!isTablet()) return 'mac';
	return matchMedia('(max-height: 499px)').matches ? 'phone' : 'pad';
}

class Device {
	ui = $state<UI>(detect());
	get phone() {
		return this.ui === 'phone';
	}
	get pad() {
		return this.ui === 'pad';
	}
	get mac() {
		return this.ui === 'mac';
	}
	constructor() {
		const update = () => {
			this.ui = detect();
			document.documentElement.dataset.ui = this.ui;
		};
		for (const q of [NARROW, '(pointer: coarse)', '(max-height: 499px)']) matchMedia(q).addEventListener('change', update);
		update();
	}
}

export const device = new Device();
