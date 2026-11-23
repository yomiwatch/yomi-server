import { render } from "solid-js/web";
// Inter, bundled (no network at runtime): latin + latin-ext, 400–700.
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-ext-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-ext-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/inter/latin-ext-600.css";
import "@fontsource/inter/latin-700.css";
import "@fontsource/inter/latin-ext-700.css";
import "./theme.css";
import "./components.css";
import App from "./App";

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing from index.html");
}
render(() => <App />, root);
