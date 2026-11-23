import { render } from "solid-js/web";
// Inter, bundled (no network at runtime): the Latin subset only (covers
// English and Dutch; anything else falls back to the system font) and only
// the weights the stylesheets use (styles.test.ts checks both).
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/inter/latin-700.css";
import "./theme.css";
import "./components.css";
import App from "./App";

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing from index.html");
}
render(() => <App />, root);
