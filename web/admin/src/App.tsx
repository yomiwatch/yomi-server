import { Route, Router, type RouteSectionProps } from "@solidjs/router";

// The product name; not translated.
const appName = "Yomi";

function Shell(props: RouteSectionProps) {
  return (
    <div class="app">
      <header class="app-header">
        <span class="app-name">{appName}</span>
      </header>
      <main>{props.children}</main>
    </div>
  );
}

// Screens are added per task; until then every path shows the empty shell.
function Placeholder() {
  return null;
}

export default function App() {
  return (
    <Router base="/admin" root={Shell}>
      <Route path="*" component={Placeholder} />
    </Router>
  );
}
