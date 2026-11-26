import { InstallSheet } from "./pwa/InstallSheet";
import { AppRouter } from "./router";
import { SessionContext, type WebSession } from "./state/session";
import { PasswordPrompt } from "./ui/PasswordPrompt";

export default function App(props: { session: WebSession }) {
  return (
    <SessionContext.Provider value={props.session}>
      <AppRouter />
      <InstallSheet />
      <PasswordPrompt />
    </SessionContext.Provider>
  );
}
