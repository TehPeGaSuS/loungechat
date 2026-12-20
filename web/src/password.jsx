// A password box with an eye inside it that shows what's typed. Long passwords
// slide sideways under the eye: with the caret, a swipe or the mouse wheel.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

export function PasswordInput({ class: cls = "input", inputRef, onToggle, ...props }) {
	const [show, setShow] = useState(false);
	const own = useRef();
	const box = inputRef || own;
	const at = useRef(null);
	// changing the type moves the caret and the scroll position: put them back
	useLayoutEffect(() => {
		const el = box.current, was = at.current;
		at.current = null;
		if (!el || !was) return;
		if (document.activeElement === el) el.setSelectionRange(was.start, was.end);
		el.scrollLeft = was.left;
	}, [show]);
	// hidden again once sent, so the browser treats it as a password, not as text
	useEffect(() => {
		const form = box.current?.form;
		if (!form) return;
		const hide = () => setShow(false);
		form.addEventListener("submit", hide);
		return () => form.removeEventListener("submit", hide);
	}, []);
	const toggle = () => {
		const el = box.current;
		at.current = { start: el.selectionStart, end: el.selectionEnd, left: el.scrollLeft };
		onToggle?.(!show);
		setShow(!show);
	};
	const wheel = (e) => {
		const el = e.currentTarget, was = el.scrollLeft;
		el.scrollLeft += e.deltaX || e.deltaY;
		if (el.scrollLeft !== was) e.preventDefault();
	};
	const label = show ? t("Hide password") : t("Show password");
	return (
		<span class="pass-box">
			<input {...props} ref={box} class={cls} type={show ? "text" : "password"} spellcheck={false} autocapitalize="off" autocorrect="off" onWheel={wheel} />
			<button type="button" class="pass-eye" title={label} aria-label={label} aria-pressed={show} disabled={props.disabled}
				onMouseDown={(e) => e.preventDefault()} onClick={toggle}><Icon name={show ? "eyeOff" : "eye"} size={18} /></button>
		</span>
	);
}
