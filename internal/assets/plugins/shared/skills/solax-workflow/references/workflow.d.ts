// The Solax Workflow Runner script API.
//
// A script is one TypeScript module:
//
//   export const meta: WorkflowMeta = { ... };              // names the run and shows its plan; needed to save it
//   export async function run(wf: Workflow, args: any) {   // required
//     ...
//     return result;                                         // any JSON value
//   }

/** Plain data that describes the script. `solax workflow save` reads it. */
interface WorkflowMeta {
  name: string;                // letters, digits, ".", "_", "-"; never starts with "wfl_"
  description: string;         // one line
  whenToUse?: string;          // shown by `solax workflow list`
  phases?: { title: string; detail?: string }[];  // the plan, in order; wf.phase(title) starts each phase
}

interface Workflow {
  /** Lists the configured bots and their availability. */
  bots(): Promise<BotInfo[]>;

  recall(type: RecalledObject["type"], id: string): Promise<RecalledObject>;

  /**
   * Use a bot name or ID, { bot }, or { runtime, machine? }.
   * A project selects its machine. A bot selects its own machine.
   * Waits for the first turn in a new session. A failure or cancellation
   * throws unless opts.failOnError is false.
   */
  task(target: string | { bot?: string; runtime?: string; machine?: string }, prompt: string, opts?: TaskOpts): Promise<TaskOutcome>;

  /**
   * Sends a follow-up to a finished task of this run in the same session and waits
   * until that turn ends. The session keeps its context.
   */
  reply(taskId: string, text: string, opts?: TaskOpts): Promise<TaskOutcome>;

  /**
   * Asks whoever started the workflow and waits for the answer. With
   * options, choice is one of them and text is an optional note.
   * Without options, text holds the answer and choice is empty.
   */
  ask(prompt: string, options?: string[]): Promise<{ choice: string; text: string }>;

  /** Waits ms milliseconds. */
  sleep(ms: number): Promise<void>;

  /** Adds a line to the workflow log. */
  log(message: string): void;

  /** Starts a phase: later steps without opts.phase belong to it. */
  phase(title: string): void;

  /**
   * Starts a round of a loop: later steps without opts.loop belong to it,
   * so the user sees the loop and its rounds. Call it at the top of each
   * round, with the same loop name. wf.round(null) ends the loop.
   * Example: for (let r = 1; r <= max; r++) { wf.round("fix", r, max); ... }
   */
  round(loop: string | null, round?: number, maxRounds?: number): void;

  /**
   * Runs all thunks at once and waits for all of them. Never throws: a
   * failed item is null. Use it when the next step needs all results.
   */
  parallel<T>(thunks: Array<() => Promise<T>>): Promise<Array<T | null>>;

  /**
   * Runs each item through all stages with no wait between stages: item A
   * can be in stage 2 while item B is still in stage 1. A stage gets
   * (previous result, item, index); the first stage gets the item as its
   * previous result. Never throws: a failed item is null.
   */
  pipeline(items: unknown[], ...stages: Array<(prev: any, item: any, index: number) => Promise<any>>): Promise<any[]>;
}

interface TaskOpts {
  /**
   * A JSON Schema with { type: "object" } at its root. The answer must end
   * with a matching JSON object. TaskOutcome.data holds the object.
   * The server requests up to two corrections if validation fails.
   * Known keywords: type, properties, required, items, enum,
   * additionalProperties.
   */
  schema?: object;
  project?: string;        // wf.task only: project name or ID to work in; default: a new project
  phase?: string;          // progress group; default: the current phase
  label?: string;          // short name in `solax workflow list <wfl_id>`
  loop?: string;           // loop name; default: the loop of wf.round
  round?: number;          // round in the loop, from 1; default: from wf.round
  maxRounds?: number;      // most rounds of the loop; default: from wf.round
  stepKey?: string;        // unique step key within this run
  failOnError?: boolean;   // default true
}

interface TaskOutcome {
  id: string;              // tsk_...
  sessionId: string;       // opaque public task session ID
  targetKind?: "direct" | "bot";
  bot?: string;
  runtime?: string;
  project: string;         // the project the task works in
  state: "done" | "failed" | "cancelled";
  result: string;          // the last task message (up to 16 KiB)
  data?: any;              // the checked JSON, when opts.schema is set
  error?: string;
}

interface BotInfo {
  id: string;
  name: string;
  machineId: string;
  machine: string;
  runtime: string;         // pi | claude | codex | ...
  online: boolean;
  description: string;
}

interface RecalledObject {
  id: string;
  type: "bot" | "machine" | "project" | "message";
  summary: string;
  links?: Record<string, string>;  // relation -> ID
}
