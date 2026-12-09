import { createApp } from "vue";
import "@fontsource/alata/latin-400.css";
import "@fontsource/instrument-sans/latin-400.css";
import "@fontsource/instrument-sans/latin-600.css";
import "@fontsource/spline-sans-mono/latin-400.css";
import "@fontsource/spline-sans-mono/latin-500.css";
import App from "./App.vue";
import { router } from "./router";
import { applyTheme, savedTheme } from "./lib/theme";
import "./style.css";

applyTheme(savedTheme());
createApp(App).use(router).mount("#app");
