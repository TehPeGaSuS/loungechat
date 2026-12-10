// Entry point: the language is loaded before any other module is evaluated,
// so t() works everywhere, module-level constants included.
import { initLanguage } from "./i18n.js";

initLanguage().then(() => import("./main.jsx"));
