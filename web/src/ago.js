import { t, fmtDate } from "./i18n.js";

// ago: a time (unix ms) as "5 min ago", or the date after a day
export const ago = (ms) => {
	const s = Math.round((Date.now() - ms) / 1000);
	if (s < 60) return t("just now");
	if (s < 3600) return t("{n} min ago", { n: Math.round(s / 60) });
	if (s < 86400) return t("{n} h ago", { n: Math.round(s / 3600) });
	return fmtDate(ms);
};
