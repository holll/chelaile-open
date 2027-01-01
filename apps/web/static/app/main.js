import { h, render } from "preact";
import App from "./App.js";
import { AccountGate } from "./views/AccountGate.js";
import { registerServiceWorker } from "./push.js";
import { clearObsoletePreferences } from "./lib/legacyStorage.js";

clearObsoletePreferences();
render(h(AccountGate, { App }), document.getElementById("root"));
void registerServiceWorker();
