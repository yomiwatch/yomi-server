import { InstallSheet } from "./pwa/InstallSheet";
import { AppRouter } from "./router";
import { SessionContext, type WebSession } from "./state/session";

export default function App(props: { session: WebSession }) {
  return (
    <SessionContext.Provider value={props.session}>
      <AppRouter />
      <InstallSheet />
    </SessionContext.Provider>
  );
}
