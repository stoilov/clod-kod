# qubike: a local AI assistant for quantum computing research

## Purpose

qubike started as a lean copy of a coding assistant for local Ollama models. The new goal is narrower and more useful. qubike becomes a research assistant for **quantum computing research**. It runs a local AI model and quantum simulators on one ordinary PC.

**Scope:** any quantum research problem that one PC can simulate (see "Research areas"). **Quantum error correction (QEC) is the first focus, not the limit.** It was chosen because the field needs work and fits a PC well.

It serves three aims:

- **Learning by doing.** qubike teaches the field through small experiments that run on the PC, each tied to a research goal, for people who know Python but are new to quantum computing.
- **Research.** qubike runs, checks, records and visualizes simulations of quantum systems (error-correcting codes and decoders, algorithms, physical models, noise), aimed at questions that are still open.
- **Papers.** Research is meant to be published. Results move from logged runs to papers through three gates (new, solid, worth it); see "From results to papers".

## Guiding principle

A local model (7–30B) is a good operator of tools, but an unreliable physicist and mathematician. So:

- **Tools do the physics.** Simulators, decoders and code calculators produce the numbers. The model plans, writes code, runs it and explains.
- **Every number has a source.** Results are tied to a recorded run with its code, parameters, seed and library versions. The model cites run IDs, and you can always ask "where did this come from?".
- **Small models get structure.** Fixed workflows ("playbooks"), compact tool outputs and checks on results make up for weaker reasoning. This builds on the small-model work already done: constrained JSON replies, tool-call repair, forgiving edits.

## Where things run

**Rule: the phone is only a screen.** The model, the agent, the code and the files all live on the PC. This is the same split as using Claude from a phone app: the app shows work that runs on servers elsewhere.

| Part | Where it runs |
|---|---|
| The model (Ollama) | PC, on the GPU |
| The agent (qubike: plans, calls tools) | PC |
| Code, files, simulations (Python, Stim…) | PC |
| Screen and keyboard | Phone, or the PC itself |

| Machine | Role |
|---|---|
| **A PC with a GPU** (Windows, macOS or Linux) | Everything above: model, agent, code and files. On Windows, Ollama runs natively, and qubike and Python run natively or in WSL. |
| **A laptop** | The same role when used on its own, with a smaller model |
| **A phone** | Client only: shows a session running on the PC |

qubike must build and run on Windows, macOS and Linux.

**Work must survive disconnects.** Tasks keep running on the PC when the phone sleeps or loses the connection, and the phone re-attaches later.

- **Now:** qubike runs in a `tmux` session on the PC (in WSL on Windows), and the phone attaches with `mosh`. Setup is in [SETUP.md](SETUP.md).
- **Next:** `qubike serve` (phase 2 below), the proper version:
  - **Sessions live on the PC** and survive any disconnect. Several can run at once, for example a long sweep in one and a chat in another.
  - **Any device can attach:** the client app on the phone or the PC (see "The client app"), or a terminal.
  - **Push notifications to the phone** when a task needs approval or finishes.
  - **Live progress** of running experiments.
  - **Reached through Tailscale:** HTTPS, and access to the home PC from anywhere, not only from home.

## What the PC can simulate

| Simulation type | Good for | Typical limit on a desktop PC |
|---|---|---|
| **Stabilizer (Clifford)**: Stim | **QEC**: codes, decoders, thresholds | Thousands of qubits, billions of shots, CPU only |
| Statevector: Qiskit Aer, qsim | General algorithms, small exact checks | About 30 qubits (memory doubles with each qubit: 30 qubits need 16 GiB) |
| Density matrix / open systems: Aer, QuTiP | Detailed noise, decoherence, leakage | About 14–15 qubits |
| Tensor networks / MPS: quimb, Aer MPS | Wide, shallow circuits | 50–100+ qubits, depending on entanglement |

QEC work runs mostly on Stim, on the CPU, so it doesn't compete with the model for the GPU.

**Windows notes:**

- Stim, sinter, PyMatching, ldpc and Qiskit (with Aer on the CPU) install with `pip`.
- Aer's GPU mode is Linux-only. QEC doesn't need it.
- sinter needs the `if __name__ == "__main__":` guard on Windows.
- WSL2 is optional and not required.

## Research areas

Areas that fit one PC, with examples of the kind of question each allows. Each new question starts with a literature check.

| Area | Example questions | Main tools |
|---|---|---|
| **Quantum error correction** (first focus) | How do new codes and decoders perform under realistic noise? | Stim, sinter, PyMatching, ldpc |
| **Algorithms and variational methods** | How do VQE and QAOA behave on small instances: optimizers, noise, trainability ("barren plateaus")? | Qiskit, PennyLane |
| **Simulating physical systems** | How large is the real Trotter error compared with the proven bounds? How do spin models and small molecules behave? | OpenFermion, QuTiP, quimb |
| **Noise, characterization and benchmarking** | How do benchmarking protocols respond to realistic, correlated or drifting noise? | Qiskit Aer, QuTiP |
| **Compilation and circuit optimization** | How far can gate and T-counts be reduced? What does routing to a hardware layout cost? | PyZX, Qiskit transpiler |
| **Quantum information theory, numerically** | Entanglement measures, channel capacities and nonlocality, often as semidefinite programs | NumPy, SciPy, CVXPY |
| **Many-body physics and tensor networks** | Larger, weakly entangled systems | quimb, MPS simulators |

## Software stack

- **Controller:** qubike, in Go, with no dependencies beyond the standard library.
- **Python session:** a long-running Python process (a Jupyter kernel) on the PC that keeps state between steps.
- **QEC:** Stim (circuits and sampling), sinter (parallel sweeps), PyMatching (matching decoder) and ldpc (BP-OSD decoder for qLDPC codes).
- **General:** Qiskit with Aer, QuTiP, quimb, and OpenQASM 3 as the exchange format.
- **Other areas, added as projects need them:** PennyLane (variational methods), OpenFermion (chemistry and physics Hamiltonians), PyZX (circuit optimization), CVXPY (semidefinite programs).
- **Plots:** matplotlib for files; the web dashboard later.

## Tools for the model

### Running experiments

- **`python`**: a persistent Python session.
- **`simulate`**: runs a circuit (QASM, Qiskit or Stim) with a chosen backend, shot count and noise model.
  - It estimates memory first and refuses runs that won't fit.
  - It returns a compact summary; the full data goes to disk.
- **Domain toolkits:** tools specific to one area, built on the general ones. QEC comes first; other areas get their own as projects need them.
- **`qec_experiment`** (QEC toolkit):
  - **Inputs:**
    - code family: repetition, surface, color, bivariate bicycle, or custom check matrices;
    - distances, rounds, and a sweep of noise strengths;
    - noise model: uniform, biased, erasure or leakage;
    - decoder: matching, BP-OSD or union-find.
  - **Outputs:** logical error rates with error bars, a threshold estimate and a plot.
  - Sweeps run in the background and can resume after a stop.
- **Later toolkits, for example:**
  - `variational_run`: optimizes a parameterized circuit and records the energy at each iteration;
  - `time_evolution`: compares Trotterized evolution with the exact result, with the error;
  - `compile`: optimizes or routes a circuit and reports the gate and T-counts before and after.
- **`circuit_info`**: qubits, depth, gate counts, T-count and connectivity, plus mapping to a hardware layout.

### Verification

- **`verify`**: checks whether two circuits are equivalent, with exact unitaries for small circuits or stabilizer tableaus. It also runs statistical tests of results against expectations.
- **`code_params`**: computes [[n, k, d]] from check matrices (distance as a bound), checks that the checks commute and the code is valid, and lists the logical operators.
- **Automatic sanity checks**, for example that the logical error rate never improves when noise increases.

### Knowledge

- **`arxiv_search`**: the arXiv API needs no key; it returns abstracts, and full papers can be fetched and summarized.
- **Local document search**: the Stim, Qiskit and PyMatching documentation plus saved papers, indexed with Ollama's embedding models, so the model looks up APIs instead of inventing them.
- **Already built** (PR #5): `web_fetch`, and `web_search` covering Wikipedia, GitHub and Brave.
- **Research notes**: one file of findings and open questions, read at the start of each session. Findings feed the paper path (see "From results to papers").

### Record keeping

- **Experiment log**: every run stores its code version, parameters, seed, library versions, results and plots under an ID.

## Visualization

- **General plots:**
  - histograms, Bloch spheres, density matrices;
  - Wigner functions (for bosonic states such as cat qubits);
  - expectation values over time;
  - entanglement entropy;
  - optimization traces and energy landscapes.
- **QEC plots:** threshold curves (logical vs. physical error rate, one curve per distance) and decoder comparisons.
- **Circuit diagrams:** SVG, from Stim and Qiskit, including before-and-after views of optimized circuits.
- **QEC views:**
  - the code lattice, with errors, syndromes and the decoder's correction drawn on it;
  - the detector error model as a graph;
  - animations over syndrome rounds.
- **Terminal:** saves PNG/SVG files, prints a short table, and shows inline images where the terminal supports it.
- **In the client app:** interactive versions of all of these; see "The client app".

## The client app (`qubike serve`)

The interface to the PC, for the phone and the PC alike.

### Requirements

- **The phone can do everything.** Every feature works on the phone, with layouts adapted to the small screen: pinch-to-zoom plots, a touch-friendly lattice, lists instead of side-by-side panes.
- **An installable web app (PWA):**
  - one codebase for phone and PC;
  - a home-screen icon and full-screen view;
  - push notifications, even when the app is closed;
  - voice input and offline caching.
- **Served over Tailscale.** A free private network between your devices:
  - **HTTPS**, which browsers require for installing web apps and for notifications;
  - **access to the home PC from anywhere**, not only from home;
  - nothing exposed to the open internet.

  The app also requires a login token.
- **Fallback:** a native Android app, only if the web app falls short in practice (for example, unreliable notifications).

### Features

**Sessions and chat**

- **Sessions list** with live badges: running, needs you, done, failed. This is the phone's home screen.
- **Chat:**
  - streamed answers;
  - collapsible tool calls (command, output, duration);
  - edits shown as diffs;
  - code shown highlighted.
- **Approve / Always / Deny buttons,** also straight from a notification.
- **Stop button and status line** (waiting, writing, running).
- **Voice input,** model picker and project file browser.

**Notifications**

- **When they fire:** approval needed, experiment finished or failed, sweep milestones.
- **Quiet hours,** and a daily digest instead of a stream of pings.

**The lab**

- **Experiment list:** status, parameters, run ID and duration, filterable by area and by any parameter (code, decoder, noise model, algorithm, …).
- **Live progress:** shots done and time left, with error-rate estimates narrowing as shots accumulate, so a sweep can be stopped once the answer is clear.
- **Re-run with changes:** a form to change a parameter and run again without involving the model.
- **Compare runs** side by side.
- **Resource monitor:** CPU, RAM, GPU and VRAM use, and which model is loaded.
- **Night shift:** queue experiments with a time budget so the PC works overnight, then a **morning report**: what ran, what was found, what needs a decision.

**General views**

- **States:** Bloch spheres, density matrices and Wigner functions, with the step of the circuit chosen by a slider.
- **Circuits:** diagrams, with before-and-after views for optimized circuits, and an "Open in Quirk" button for small ones.
- **Optimization runs:** energy or cost over iterations, live, for variational methods.
- **Time evolution:** observables over time, with the exact and approximate results compared.

**Error-correction views** (the first domain; other areas get their own views as projects need them)

- **Interactive threshold plots:**
  - log scale, one curve per distance;
  - hover a point for its shots, confidence interval and run ID;
  - an automatic estimate of the crossing point (the threshold).
- **Code views:**
  - a card with [[n, k, d]] and the check matrices;
  - the Tanner graph;
  - **bivariate bicycle codes drawn on a torus.**
- **An interactive lattice:**
  1. tap qubits to inject X or Z errors;
  2. watch the syndrome light up;
  3. see the decoder's correction;
  4. see whether the logical qubit survived.
- **Circuit views:** Stim's own diagrams (timelines, detector slices, the 3D matching graph), with "Open in Crumble" and "Open in Quirk" buttons. These free browser tools are widely used in the field for editing Stim circuits and exploring small circuits.
- **Noise-model editor:** sliders for error rates and bias, with a preview of what each setting means. It is shared by all areas.

**Explanations and proofs**

Helper texts make the math understandable, wherever it appears:

- **Everywhere:** every concept (syndrome, stabilizer, threshold, logical operator, bias, …) links to an explainer, and so does every plot, code card and result.
- **Three levels per explainer:**
  1. **intuition**: a picture and a few sentences;
  2. **worked example** with small numbers;
  3. **proof**: the real math, with formulas rendered properly (LaTeX in the browser).
- **Correctness:**
  - explainers drafted by the model are marked **"unverified"** until a person has checked them;
  - wherever possible, a claim has a **"check numerically" button** that confirms it on the actual objects, for example that stabilizers commute or that k = 12.
- **Stored as files with formulas in the research repository:** versioned, and reusable as a paper's background section.
- **Examples:**
  - why measuring stabilizers finds errors without disturbing the stored information;
  - why distance d corrects up to ⌊(d−1)/2⌋ errors;
  - how decoding becomes minimum-weight matching;
  - how bias changes which errors matter;
  - how a bivariate bicycle code's [[n, k, d]] follows from its two polynomials;
  - why Grover's search needs about √N steps;
  - how Trotter error grows with the time step;
  - why entangled states violate Bell inequalities.

**Learning**

- **A learning-path tracker** for the steps under "Learning path". Each lesson combines an explainer, an interactive widget (often the lattice) and a small task.
- **Glossary on hover,** and an **"explain this plot"** button on every figure.

**Papers**

- **A findings board** following "From results to papers": finding → new? → solid? → draft → worth it? → published, with each gate's evidence attached.
- **Draft preview:** the PDF, where hovering a number shows the run it came from, and numbers without a run are flagged.

**Trust**

- **Click any number** in the chat to open the run that produced it; numbers without a source are marked.
- **Activity log:** every command run and every file changed, with who approved it and when.

### First version (phase 2)

1. Sessions, chat, approval buttons, status line, notifications. This replaces mosh + tmux.
2. Experiment list with live progress, and interactive threshold plots.
3. The morning report.
4. Installable web app over Tailscale.

The other views arrive with the phases that build their tools.

## The AI side

- **Models:** the largest model the GPU holds (20–30B models work well); 7–14B models remain supported through small-model mode.
- **Playbooks:** fixed step-by-step workflows, for example:
  - threshold study;
  - evaluating a new code;
  - comparing decoders;
  - reproducing a paper's figure.
- **Tutor mode:** explains each concept through a small experiment, at the user's level.
- **Optional, later:**
  - an opt-in cloud model for hard reasoning, with simulations staying local;
  - fine-tuning on Stim and Qiskit code;
  - running on real hardware through IBM Quantum's free tier.

## Learning path

Each step leaves a runnable experiment, a plot and a short note in the project.

**Foundations** (shared by every area)

1. **Qubits, gates and measurement:** superposition, the Bloch sphere, and why measurement is probabilistic.
2. **Entanglement:** Bell states, and why correlations can be stronger than any classical ones.
3. **Circuits and simulators:** the same circuit as a statevector, as samples, and as a Stim circuit; what each simulator can and can't do.
4. **Noise:** density matrices, Pauli errors (X/Z), decoherence, and why qubits can't simply be copied.

**Tracks** (follow one per project)

- **QEC track** (the first project):
  1. the classical repetition code: majority vote, and why redundancy helps;
  2. stabilizers: detecting errors without looking at the data;
  3. the repetition code in Stim: a first threshold plot;
  4. the surface code: matching decoders and the ~1% threshold;
  5. biased noise and the XZZX surface code;
  6. qLDPC and bivariate bicycle codes: BP-OSD decoding, then reproducing IBM's [[144,12,12]] "gross code" results;
  7. the first research question, below.
- **Algorithms track:** the quantum Fourier transform and Grover's search; phase estimation; variational methods (VQE, QAOA).
- **Simulation track:** Hamiltonians and time evolution; Trotterization and its error; small spin models and molecules.
- **Information track:** entanglement measures, quantum channels, nonlocality.

Other tracks are added when a project needs them.

## First research question

**How do bivariate bicycle (BB) codes perform under biased noise, compared with surface codes tailored to bias?**

- **BB codes** (Bravyi et al., IBM, *Nature* 2024) need far fewer qubits than surface codes for the same protection. They were studied mainly under unbiased circuit-level noise.
- **Surface codes under bias** are well studied (XZZX, tailored surface codes), and bias-tailored qLDPC codes exist (e.g. Roffe et al., 2023). Work on BB codes under bias may exist already, so **a literature check on arXiv comes first**.
- **Questions likely to still be open:**
  - Can BB codes be Clifford-deformed to use bias, as XZZX does for surface codes?
  - Which decoders work best under bias?
  - How much survives realistic gates that don't preserve bias?
- **Milestone before anything new:** reproduce the known results, the surface-code threshold and the gross-code error rates, locally. This also validates the toolchain.

## Later directions

Candidate projects in other areas, each sized for one PC. Each starts with a literature check, then reproduces a known result:

- **Trotter error in practice:** how the real error on concrete models compares with the proven bounds.
- **Variational methods under noise:** which optimizers and circuit shapes stay trainable as noise grows.
- **Circuit optimization:** gate and T-count reductions for common subroutines, checked for equivalence.
- **Benchmarking under realistic noise:** how benchmarking protocols respond to correlated or drifting noise.

## From results to papers

Research produces papers. Every result moves along one path, from a logged run to a possible publication, and **three gates** decide when a paper is worth writing and publishing. qubike prepares the evidence for each gate; **a person makes every gate decision**.

### Where research lives

- **Experiments, notes and drafts go in a separate, private research repository,** not in this public tool repository. Unpublished results stay private until they are published, so nobody can take them first.
- The tool (qubike) stays public.

### Stages

| Stage | What exists | Produced by |
|---|---|---|
| 1. **Logged run** | Code, parameters, seed, library versions, results, plots | Automatically, for every experiment |
| 2. **Finding** | A note in the research notes: one claim, the runs that support it, and why it matters | The model drafts it when a result is new or unexpected; you confirm it |
| 3. **Gate 1: is it new?** | A recorded literature check: the arXiv searches run, the closest papers, and how this result differs | `arxiv_search`, then you judge |
| 4. **Gate 2: is it solid?** | The verification checklist below, passed | Verification tools, then you check |
| 5. **Draft** | A paper in `papers/<topic>/`, with every figure regenerated by a script from logged runs | The `paper` playbook |
| 6. **Gate 3: is it enough?** | The readiness checklist below, answered, ideally with feedback from someone who works in the field | You decide |
| 7. **Published** | An arXiv preprint, code and data archived with a DOI, and optionally a journal submission | You submit |

### Gate 2: verification checklist

- **Baseline reproduced:** the same setup reproduces a known published result, such as the surface-code threshold.
- **Error bars on every number,** with enough shots that the conclusion doesn't depend on noise.
- **Cross-checks:** a second decoder or method, or an independent implementation, agrees.
- **Robust:** the result holds across seeds, nearby parameters, and larger code distances where they apply.
- **Reproducible:** one command regenerates every figure from the log.

### Gate 3: is it worth a paper?

Write and publish when all of these hold:

- **A clear claim** can be stated in one sentence, and the evidence supports it.
- **It's new,** according to the Gate 1 record. A careful reproduction, a negative result or a useful dataset can also qualify, if stated as such.
- **It matters to others,** for example because it changes which code or decoder someone would choose, or explains an open puzzle.
- **It's complete enough:** the obvious questions a reviewer would ask are answered, or listed as limitations.

When a result isn't ready, it stays a finding, possibly in a short internal note, until it is. Not every finding becomes a paper.

### Writing and publishing

- **The `paper` playbook** assembles:
  - a LaTeX draft from the findings, figures and logs;
  - a bibliography in BibTeX, from the arXiv searches;
  - a PDF built with Tectonic, a LaTeX engine that is a single program on Windows, macOS and Linux.
- **Every number in the paper is traced to a run ID.** A check flags any number without one.
- **The model drafts, you write.** You check every sentence, and the paper says how AI tools were used. Journals and arXiv don't accept AI systems as authors and expect such use to be disclosed.
- **Publishing:**
  - an arXiv preprint in quant-ph. First-time submitters may need an endorsement from an established author in the category;
  - code and data archived with a DOI, for example a Zenodo release of the research repository;
  - optionally a journal. *Quantum* is open access and takes submissions straight from arXiv; *PRX Quantum* and *Physical Review A* are other common venues for quantum computing research.

## Phases

| Phase | Contents |
|---|---|
| **0** | **Cross-platform qubike** on Windows, macOS and Linux; setup guide and start scripts; phone access through mosh + tmux (PR #7) |
| **1** | Persistent Python session, `qec_experiment`, `plot`, experiment log. First end-to-end test: learning-path step 4, the repetition-code threshold plot (`scripts/check_quantum.py` already shows it outside qubike). Specification: `docs/specs/phase1.md`. |
| **2** | **`qubike serve` and the client app, first version:** sessions on the PC, chat with approvals, notifications, experiment list with live progress and threshold plots, morning report; installable web app over Tailscale |
| **3** | `verify`, `code_params`, automatic result checks |
| **4** | `arxiv_search`, local document search, research notes, playbooks, tutor mode; in the app: explanations and proofs, the learning tracker, the interactive lattice, code and circuit views, the noise-model editor, night shift |
| **5** | **Papers:** the findings log, the gate records, the `paper` playbook (LaTeX template, figures from the log, BibTeX, Tectonic build, number-to-run check); in the app: the findings board and draft preview |
| **6** | **More research areas:** domain toolkits, views and learning tracks for the next projects (algorithms, simulation of physical systems, compilation, …) |
| **7** | GPU and tensor-network simulation, real hardware |

## Open decisions

- Creating the private research repository for experiments, notes and drafts, before the first real research results.

## Decided

- **The name is qubike** (qubit + bike), replacing the working name "clod". The Python package is `qubike`, and the quantum Python environment lives in `~/qubike-lab`.
- **The phone is only a screen.** The model, agent, code and files run on the PC, and work survives disconnects. Until `qubike serve` exists, the phone uses mosh + tmux.
- **Scope is all of quantum computing research.** Error correction is the first focus, not the limit.
- **The client is an installable web app served over Tailscale,** with every feature available on the phone. Tailscale also gives access to the home PC from anywhere. A native Android app is only a fallback.
- **Research aims at papers.** Every research thread follows the path from logged runs to publication, and a person decides at each of the three gates.
