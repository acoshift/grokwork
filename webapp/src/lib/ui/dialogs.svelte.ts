export interface ConfirmOptions {
	title: string;
	message?: string;
	ok: string;
	danger?: boolean;
}

/** The one alert on screen and the last message. Both are drawn by the root layout. */
class Dialogs {
	confirming = $state.raw<ConfirmOptions & { done: (ok: boolean) => void }>();
	toast = $state.raw<{ text: string; bad: boolean; n: number }>();
	#n = 0;
	#timer: ReturnType<typeof setTimeout> | undefined;

	confirm = (o: ConfirmOptions) =>
		new Promise<boolean>((resolve) => {
			this.confirming?.done(false);
			this.confirming = {
				...o,
				done: (ok) => {
					this.confirming = undefined;
					resolve(ok);
				}
			};
		});

	say = (text: string, bad = false) => {
		this.toast = { text, bad, n: ++this.#n };
		clearTimeout(this.#timer);
		this.#timer = setTimeout(() => (this.toast = undefined), bad ? 8000 : 3500);
	};

	hush = () => (this.toast = undefined);
}

export const dialogs = new Dialogs();

/** Runs a write. Shows the server's reason when it refuses, and reports whether
 * it went through. */
export async function act(fn: () => Promise<unknown>, done?: string): Promise<boolean> {
	try {
		await fn();
		if (done) dialogs.say(done);
		return true;
	} catch (err) {
		dialogs.say((err as Error).message, true);
		return false;
	}
}
