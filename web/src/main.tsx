import { render } from "preact";
import "@shared/tokens.css";
import "./styles.css";
import { App } from "./App";

render(<App />, document.getElementById("root")!);
