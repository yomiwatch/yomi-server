import { render } from "solid-js/web";
// Inter, bundled (no network at runtime).
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-600.css";
import "./theme.css";
import App from "./App";

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing from index.html");
}
render(() => <App />, root);
