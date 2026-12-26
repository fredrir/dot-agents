import { expect, test } from "bun:test";
import * as fs from "node:fs";
import { bash, Lead, send, start, use, wait } from "./lead.ts";
import { script } from "./model.ts";

const alive = (pid: number) => {
  try {
    return process.kill(pid, 0);
  } catch {
    return false;
  }
};
const count = (n: number) => Array.from({ length: n }, (_, i) => i);

function scenario(name: string, run: () => Promise<void>): void {
  test.concurrent(name, run, 40_000);
}

// Answers

scenario("answers arrive with their formatting", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { say: "# A\n- one\n- two" })] });
  await lead.hears(/a finished:\n\n# A\n- one\n- two/);
  expect(lead.notes).toEqual([]);
});

scenario("an answer survives a later message", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { sleep: 1500, say: "THE REPORT" })] });
  await lead.until(() => lead.model.requests.length >= 3, "the worker");
  lead.prompt("/dot-agents message a FYI");
  await lead.hears(/a finished:\n\nTHE REPORT\n\nECHO<<Message from lead:/);
});

scenario(
  "text before an empty last reply, an error or an interrupt is kept",
  async () => {
    await using lead = new Lead();
    const report = (name: string) => ({
      say: `REPORT ${name}`,
      use: [use("bash", { command: "true" })],
    });
    lead.run({
      use: [
        start("a", report("A"), { say: "" }),
        start("b", report("B"), { fail: "no quota" }),
        start("c", report("C"), bash("sleep 30")),
      ],
    });
    await lead.hears(/a finished:\n\nREPORT A/);
    await lead.hears(/b failed: .*no quota.*REPORT B/s);
    await lead.until(() => lead.workerSaw("REPORT C"), "c");
    await Bun.sleep(300);
    lead.prompt("/dot-agents interrupt c");
    await lead.hears(/c was interrupted\. Its last output:\n\nREPORT C/);
  },
);

scenario("a long answer is shortened and saved", async () => {
  await using lead = new Lead({ answerLimit: 3000 });
  const answer = count(300)
    .map((i) => `finding ${i + 1} ${"detail ".repeat(8)}`)
    .join("\n");
  lead.run({ use: [start("a", { say: answer })] });
  await lead.hears(/finding 300/);
  expect(lead.heard.length).toBeLessThan(3800);
  expect(lead.heard).toMatch(
    /300 lines.*finding 1 .*\[\.\.\. lines \d+-\d+ cut \.\.\.\].*finding 300 /s,
  );
  const file = /Full answer: (.*)\]/.exec(lead.heard)?.[1] ?? "";
  expect(fs.readFileSync(file, "utf8")).toBe(answer.trim());
});

scenario("Esc does not lose an answer, and does not start a turn", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { say: "PRECIOUS" })] }, bash("sleep 20"));
  await lead.until(() => lead.workerSaw("PRECIOUS"), "the worker");
  await Bun.sleep(700);
  lead.escape();
  await lead.hears(/PRECIOUS/, 3000);
  const requests = lead.model.requests.length;
  await Bun.sleep(700);
  expect(lead.model.requests.length).toBe(requests);
  expect(lead.messages.length).toBe(1);
});

scenario("answers that arrive during a tool call come together", async () => {
  await using lead = new Lead();
  lead.run(
    { use: [start("a", { say: "A" }), start("b", { sleep: 600, say: "B" })] },
    bash("sleep 2"),
  );
  await lead.hears(/a finished:\n\nA\n\nb finished:\n\nB/);
  expect(lead.messages.length).toBe(1);
});

scenario("an answer arrives while the lead compacts", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { sleep: 1200, say: "DURING" })] });
  await lead.until(() => lead.settled, "the first turn");
  lead.command({ type: "compact" });
  await lead.hears(/DURING/);
});

// Waiting

scenario("wait_agent returns the answer, once", async () => {
  await using lead = new Lead();
  lead.run(
    { use: [start("a", { sleep: 600, say: "slow" }), use("wait_agent")] },
    wait(),
  );
  await lead.until(() => lead.settled, "the lead");
  const waits = lead.results.filter((result) => result.tool === "wait_agent");
  expect(waits.map((result) => result.text)).toEqual([
    "a finished:\n\nslow",
    "Nobody else is working.",
  ]);
  expect(lead.messages).toEqual([]);
});

scenario("wait_agent stops after its timeout, and 0 only checks", async () => {
  await using lead = new Lead();
  lead.run(
    { use: [start("a", { sleep: 4000, say: "late" })] },
    wait({ timeout_seconds: 0 }),
    wait({ timeout_seconds: 0.5 }),
  );
  await lead.until(() => lead.settled, "the lead", 3500);
  const waits = lead.results.filter((result) => result.tool === "wait_agent");
  expect(waits.map((result) => result.text)).toEqual([
    "Nothing arrived in time.",
    "Nothing arrived in time.",
  ]);
});

scenario("the user can end the lead's wait", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { sleep: 4000, say: "late" })] }, wait());
  await lead.until(() => lead.result("subagent"), "the worker");
  await Bun.sleep(500);
  lead.prompt("HELLO");
  await lead.until(
    () => lead.result("wait_agent") === "Stopped waiting.",
    "the wait to end",
    1500,
  );
  await lead.until(
    () => lead.model.requests.some((request) => request.last === "HELLO"),
    "the model to see it",
  );
  await lead.hears(/late/);
});

scenario("Esc ends the lead's wait and keeps the worker", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { sleep: 2500, say: "late" })] }, wait());
  await lead.until(() => lead.result("subagent"), "the worker");
  await Bun.sleep(500);
  lead.escape();
  await lead.until(() => lead.settled, "the lead to stop", 1500);
  await lead.hears(/late/);
});

scenario("a worker does not wait for nobody", async () => {
  await using lead = new Lead();
  lead.run({
    use: [start("a", wait(), { say: "went on" }), start("b", { say: "B" })],
  });
  await lead.hears(/a finished:\n\nwent on/);
});

scenario("a worker can wait for the lead's reply", async () => {
  await using lead = new Lead();
  lead.run(
    {
      use: [
        start("a", { use: [send("lead", "which one?"), use("wait_agent")] }),
      ],
    },
    bash("sleep 1.5"),
    { use: [send("a", "the red one")] },
  );
  await lead.hears(/a finished:\n\nECHO<<Message from lead:\n\nthe red one>>/);
});

// Messages

scenario("workers talk to each other and to the lead", async () => {
  await using lead = new Lead();
  lead.run({
    use: [
      start("a", wait()),
      start(
        "b",
        bash("sleep 0.5"),
        { use: [send("a", "hi a"), send("lead", "hi lead")] },
        { say: "sent" },
      ),
    ],
  });
  await lead.hears(/Message from b:\n\nhi lead/);
  await lead.hears(/a finished:\n\nECHO<<Message from b:\n\nhi a>>/);
});

scenario("a message steers a working worker", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", bash("sleep 2.5"))] });
  await lead.until(() => lead.model.requests.length >= 3, "the worker");
  await Bun.sleep(700);
  lead.prompt("/dot-agents message a two\n  lines");
  await lead.hears(
    /a finished:\n\nECHO<<Message from lead:\n\ntwo\n {2}lines>>/,
  );
});

scenario("no message is lost around the start and end of runs", async () => {
  await using lead = new Lead({ idleMinutes: 0.003 });
  lead.run({ use: [start("a", { say: "m0" })] });
  await lead.hears(/m0/);
  for (const i of count(14)) {
    lead.prompt(
      `/dot-agents message a <m${i}>\n${script({ say: `did <m${i}>` })}`,
    );
    await Bun.sleep(40 + ((i * 137) % 420));
  }
  await lead.hears(/did <m13>/);
  for (const i of count(14)) expect(lead.workerSaw(`<m${i}>\n`)).toBe(true);
});

scenario("a fork knows the conversation", async () => {
  await using lead = new Lead();
  lead.prompt(`remember XYZZY\n${script({ say: "noted" })}`);
  await lead.until(() => lead.settled, "the first turn");
  lead.run({
    use: [
      use("subagent_fork", { name: "f", prompt: script({ say: "forked" }) }),
    ],
  });
  await lead.hears(/f finished:\n\nforked/);
  expect(lead.workerSaw("remember XYZZY")).toBe(true);
});

// Interrupting

scenario("an interrupt works at any point of the start", async () => {
  await using lead = new Lead();
  const delays = [0, 60, 120, 200, 300, 450, 700];
  lead.run({ use: delays.map((ms) => start(`w${ms}`, { stream: 2000 })) });
  await lead.until(() => lead.results.length === delays.length, "the workers");
  const began = Date.now();
  for (const ms of delays) {
    await Bun.sleep(Math.max(0, began + ms - Date.now()));
    lead.prompt(`/dot-agents interrupt w${ms}`);
  }
  for (const ms of delays)
    await lead.hears(new RegExp(`w${ms} was interrupted`), 8000);
});

scenario("a message right after an interrupt is not lost", async () => {
  await using lead = new Lead();
  const then = (name: string) => [
    use("interrupt_agent", { agent: name }),
    send(name, `NEW TASK\n${script({ say: `${name} did it` })}`),
  ];
  lead.run(
    {
      use: [
        start("early", { stream: 2000 }),
        ...then("early"),
        start("slow", { use: [use("stops_slowly")] }),
      ],
    },
    bash("sleep 2"),
    { use: then("slow") },
  );
  await lead.hears(/early was interrupted/);
  await lead.hears(/early finished:\n\nearly did it/);
  await lead.hears(/slow finished:\n\nslow did it/);
});

scenario("an interrupted worker keeps a task it has not seen", async () => {
  await using lead = new Lead({ concurrency: 1 });
  lead.run({
    use: [
      start("a", { stream: 2000 }),
      start("b", { say: "the task" }),
      use("interrupt_agent", { agent: "b" }),
    ],
  });
  await lead.hears(/b was interrupted\./);
  lead.prompt("/dot-agents interrupt a");
  await lead.hears(/a was interrupted/);
  expect(lead.heard).not.toContain("b finished");
  lead.prompt("/dot-agents message b go on");
  await lead.hears(/b finished:\n\nthe task/);
});

scenario("an interrupt includes the workers below", async () => {
  await using lead = new Lead({ maxDepth: 2 });
  lead.run({
    use: [start("p", { use: [start("c", { stream: 400 })] }, bash("sleep 30"))],
  });
  await lead.until(
    () => lead.model.active && lead.workerSaw("Started p/c"),
    "both workers",
  );
  await Bun.sleep(500);
  lead.run({ use: [use("interrupt_agent", { agent: "p" })] });
  await lead.hears(/p was interrupted/);
  expect(lead.result("interrupt_agent")).toBe("Interrupting p, p/c.");
  await Bun.sleep(1500);
  expect(lead.model.active).toBe(0);
  expect(lead.heard).not.toContain("p finished");
});

scenario("a worker that ignores an interrupt is stopped", async () => {
  await using lead = new Lead({ concurrency: 1 });
  lead.run({
    use: [
      start("a", { use: [use("ignores_abort")] }),
      start("b", { say: "B" }),
    ],
  });
  await lead.until(() => lead.model.requests.length >= 3, "the worker");
  await Bun.sleep(500);
  lead.prompt("/dot-agents interrupt a");
  await lead.hears(/a was interrupted/, 18_000);
  await lead.hears(/b finished:\n\nB/);
});

// Concurrency

scenario("nine workers run at once", async () => {
  await using lead = new Lead({ concurrency: 9 });
  lead.run({
    use: count(9).map((i) => start(`w${i}`, { sleep: 4000, say: `r${i}` })),
  });
  for (const i of count(9))
    await lead.hears(new RegExp(`w${i} finished:\n\nr${i}`));
  expect(lead.model.peak).toBeGreaterThanOrEqual(9);
});

scenario("workers run in order, within the limit", async () => {
  await using lead = new Lead({ concurrency: 2 });
  lead.run({
    use: count(8).map((i) => start(`w${i}`, { sleep: 200 + i, say: `r${i}` })),
  });
  await lead.hears(/r7/);
  const order = lead.model.requests.flatMap(({ step }) =>
    step !== "echo" && "sleep" in step ? [step.sleep - 200] : [],
  );
  expect(order).toHaveLength(8);
  // Two start together, so neighbors may swap.
  order.forEach((worker, i) =>
    expect(Math.abs(worker - i)).toBeLessThanOrEqual(1),
  );
  expect(lead.model.peak).toBeLessThanOrEqual(3); // two workers and the lead
});

scenario("workers that wait make room, and queue to go on", async () => {
  await using lead = new Lead({ concurrency: 2 });
  lead.run({
    use: count(8).map((i) => start(`w${i}`, wait(), { stream: 40 })),
  });
  await lead.until(() => lead.results.length === 8, "the workers");
  for (const round of count(6))
    for (const i of count(8)) {
      lead.prompt(`/dot-agents message w${i} ping ${round}`);
      await Bun.sleep(15);
    }
  for (const i of count(8)) await lead.hears(new RegExp(`w${i} finished`));
  expect(lead.model.peak).toBeLessThanOrEqual(3);
});

scenario(
  "a worker can wait for its own worker with a single slot",
  async () => {
    await using lead = new Lead({ maxDepth: 2, concurrency: 1 });
    lead.run({
      use: [
        start("p", { use: [start("c", { say: "inner" }), use("wait_agent")] }),
      ],
    });
    await lead.hears(/p finished:\n\nECHO<<p\/c finished:\n\ninner>>/);
  },
);

// Processes

scenario(
  "an idle worker is stopped later and continues its conversation",
  async () => {
    await using lead = new Lead({ idleMinutes: 0.02 });
    lead.run({ use: [start("a", { say: "first" })] });
    await lead.hears(/first/);
    expect(lead.descendants()).toHaveLength(2); // the kernel and the worker
    await lead.until(
      () => lead.descendants().length === 1,
      "the worker to stop",
      4000,
    );
    lead.prompt(`/dot-agents message a ${script({ say: "second" })}`);
    await lead.hears(/a finished:\n\nsecond/);
    expect(
      lead.model.requests.some((request) =>
        /"first".*Message from lead/s.test(request.text),
      ),
    ).toBe(true);
  },
);

scenario("work that an extension does in the background counts", async () => {
  await using lead = new Lead();
  lead.run({
    use: [
      start(
        "a",
        { use: [use("works_in_background")] },
        { say: "waiting for it" },
      ),
    ],
  });
  await lead.hears(/a finished:\n\nwaiting for it/);
  await lead.hears(/a finished:\n\nECHO<<CONTENT READY>>/);
});

scenario("a message that another extension takes is reported", async () => {
  await using lead = new Lead();
  lead.run(
    { use: [use("subagent", { name: "a", prompt: "TAKE THIS MESSAGE" })] },
    wait(),
  );
  await lead.until(
    () => /a did not run/.test(lead.heard + lead.result("wait_agent")),
    "the report",
  );
});

scenario("a crashed worker is reported and can continue", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", bash("kill -9 $PPID"))] });
  await lead.hears(/a failed: pi exited: signal: killed$/m);
  expect(lead.heard).not.toContain("Warning");
  lead.prompt(`/dot-agents message a ${script({ say: "alive" })}`);
  await lead.hears(/a finished:\n\nalive/);
});

scenario("quitting leaves no processes behind", async () => {
  await using lead = new Lead();
  lead.run({
    use: [start("a", { stream: 5000 }), start("b", bash("sleep 61"))],
  });
  await lead.until(
    () => lead.model.active && lead.descendants().length >= 4,
    "the workers",
  );
  const pids = lead.descendants();
  await lead.quit();
  await lead.until(() => !pids.some(alive), "the processes to end", 3000);
});

scenario("a new session says which workers it stopped", async () => {
  await using lead = new Lead();
  lead.run({ use: [start("a", { stream: 5000 }), start("b", { say: "B" })] });
  await lead.hears(/b finished/);
  lead.command({ type: "new_session" });
  await lead.hears(/stopped these workers before they finished: a\./);
});

for (const signal of ["SIGTERM", "SIGKILL"] as const)
  scenario(
    `the user hears about a kernel that ends with ${signal}`,
    async () => {
      await using lead = new Lead();
      lead.run({ use: [start("a", { stream: 5000 })] });
      await lead.until(() => lead.model.active, "the worker");
      await lead.until(() => lead.status.includes("1 running"), "the status");
      const kernel = lead.descendants()[0] ?? 0;
      process.kill(kernel, signal);
      await lead.until(
        () => /dot-agents stopped/.test(lead.notes.join()),
        "the notice",
        9000,
      );
      expect(lead.status.at(-1)).toBeUndefined();
    },
  );

// Settings and mistakes

scenario(
  "workers have every tool, except to start and interrupt workers",
  async () => {
    await using lead = new Lead();
    lead.run({ use: [start("a", { say: "A" })] });
    await lead.hears(/A/);
    const toolsOf = (text: string) =>
      lead.model.requests.find((request) => request.text.includes(text))?.tools;
    expect(toolsOf("subagent")).toEqual(
      expect.arrayContaining(["subagent", "subagent_fork", "interrupt_agent"]),
    );
    const worker = toolsOf("a worker started by") ?? [];
    expect(worker).toEqual(
      expect.arrayContaining(["bash", "works_in_background", "send_message"]),
    );
    expect(worker.filter((tool) => /^subagent|interrupt/.test(tool))).toEqual(
      [],
    );
  },
);

scenario("mistakes get clear errors", async () => {
  await using lead = new Lead();
  lead.run({
    use: [
      use("subagent", { name: "a b", prompt: "x" }),
      use("subagent", { name: "lead", prompt: "x" }),
      start("ok", { say: "1" }),
      start("ok", { say: "2" }),
      use("subagent", { name: "d", prompt: "x", cwd: "/nope" }),
      send("zz", "x"),
      send("lead", "x"),
      use("interrupt_agent", { agent: "zz" }),
    ],
  });
  await lead.until(() => lead.settled, "the lead");
  expect(lead.results.map((result) => result.isError)).toEqual([
    true,
    true,
    false,
    true,
    true,
    true,
    true,
    true,
  ]);
});

for (const config of [
  '{"concurency": 9}',
  '{"concurrency": 0}',
  '{"thinking": "ultra"}',
  "{nope",
])
  scenario(`a bad config is reported: ${config}`, async () => {
    await using lead = new Lead(config);
    await lead.until(() => lead.notes.length, "the notice");
    expect(lead.notes[0]).toContain("dot-agents.json");
  });
