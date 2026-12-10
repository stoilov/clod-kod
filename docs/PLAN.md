# clod: a local AI assistant for quantum error-correction research

## Purpose

clod started as a lean copy of a coding assistant for local Ollama models. The new goal is narrower and more useful. clod becomes a research assistant for **quantum computing, starting with quantum error correction (QEC)**. It runs a local AI model and quantum simulators on one ordinary PC.

It serves two aims:

- **Learning by doing.** clod teaches the field through small experiments that run on the PC, each tied to a research goal, for people who know Python but are new to quantum computing.
- **Research.** clod runs, checks, records and visualizes simulations of error-correcting codes and decoders, aimed at questions that are still open.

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
| The agent (clod: plans, calls tools) | PC |
| Code, files, simulations (Python, Stim…) | PC |
| Screen and keyboard | Phone, or the PC itself |

| Machine | Role |
|---|---|
| **A PC with a GPU** (Windows, macOS or Linux) | Everything above: model, agent, code and files. On Windows, Ollama runs natively, and clod and Python run natively or in WSL. |
| **A laptop** | The same role when used on its own, with a smaller model |
| **A phone** | Client only: shows a session running on the PC |

clod must build and run on Windows, macOS and Linux.

**Work must survive disconnects.** Tasks keep running on the PC when the phone sleeps or loses the connection, and the phone re-attaches later.

- **Now:** clod runs in a `tmux` session on the PC (in WSL on Windows), and the phone attaches with `mosh`. Setup is in [SETUP.md](SETUP.md).
- **Next:** `clod serve` (phase 2 below), the proper version:
  - **Sessions live on the PC** and survive any disconnect. Several can run at once, for example a long sweep in one and a chat in another.
  - **Any device can attach:** the phone's browser (it can be added to the home screen), a terminal, or the PC itself.
  - **Push notifications to the phone** when a task needs approval or finishes.
  - **Live progress** of running experiments, and the plots and dashboard described under Visualization.
  - **Security:** a token, home network only, Tailscale for outside access.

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

## Software stack

- **Controller:** clod, in Go, with no dependencies beyond the standard library.
- **Python session:** a long-running Python process (a Jupyter kernel) on the PC that keeps state between steps.
- **QEC:** Stim (circuits and sampling), sinter (parallel sweeps), PyMatching (matching decoder) and ldpc (BP-OSD decoder for qLDPC codes).
- **General:** Qiskit with Aer, QuTiP, quimb, and OpenQASM 3 as the exchange format.
- **Plots:** matplotlib for files; the web dashboard later.

## Tools for the model

### Running experiments

- **`python`**: a persistent Python session.
- **`simulate`**: runs a circuit (QASM, Qiskit or Stim) with a chosen backend, shot count and noise model.
  - It estimates memory first and refuses runs that won't fit.
  - It returns a compact summary; the full data goes to disk.
- **`qec_experiment`**: the main tool.
  - **Inputs:**
    - code family: repetition, surface, color, bivariate bicycle, or custom check matrices;
    - distances, rounds, and a sweep of noise strengths;
    - noise model: uniform, biased, erasure or leakage;
    - decoder: matching, BP-OSD or union-find.
  - **Outputs:** logical error rates with error bars, a threshold estimate and a plot.
  - Sweeps run in the background and can resume after a stop.
- **`circuit_info`**: qubits, depth, gate counts, T-count and connectivity, plus mapping to a hardware layout.

### Verification

- **`verify`**: checks whether two circuits are equivalent, with exact unitaries for small circuits or stabilizer tableaus. It also runs statistical tests of results against expectations.
- **`code_params`**: computes [[n, k, d]] from check matrices (distance as a bound), checks that the checks commute and the code is valid, and lists the logical operators.
- **Automatic sanity checks**, for example that the logical error rate never improves when noise increases.

### Knowledge

- **`arxiv_search`**: the arXiv API needs no key; it returns abstracts, and full papers can be fetched and summarized.
- **Local document search**: the Stim, Qiskit and PyMatching documentation plus saved papers, indexed with Ollama's embedding models, so the model looks up APIs instead of inventing them.
- **Already built** (PR #5): `web_fetch`, and `web_search` covering Wikipedia, GitHub and Brave.
- **Research notes**: one file of findings and open questions, read at the start of each session.

### Record keeping

- **Experiment log**: every run stores its code version, parameters, seed, library versions, results and plots under an ID.

## Visualization

- **Standard plots:** threshold curves (logical vs. physical error rate, one curve per distance), decoder comparisons, histograms, Bloch spheres and state plots.
- **Circuit diagrams:** SVG, from Stim and Qiskit.
- **QEC views:**
  - the code lattice, with errors, syndromes and the decoder's correction drawn on it;
  - the detector error model as a graph;
  - animations over syndrome rounds.
- **Terminal:** saves PNG/SVG files, prints a short table, and shows inline images where the terminal supports it.
- **`clod serve` dashboard:**
  - a browsable experiment list with plots;
  - live progress of running sweeps;
  - an interactive lattice view (click to add errors and watch the decoder respond);
  - access from the phone.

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

1. **Classical repetition code:** majority vote, and why redundancy helps.
2. **Qubits, Pauli errors (X/Z) and measurement:** why qubits can't simply be copied.
3. **Stabilizers:** detecting errors without looking at the data.
4. **Repetition code in Stim:** a first threshold plot.
5. **Surface code:** matching decoders and the ~1% threshold.
6. **Biased noise** and the XZZX surface code.
7. **qLDPC and bivariate bicycle codes:** BP-OSD decoding, then reproducing IBM's [[144,12,12]] "gross code" results.
8. **The research question** below.

## First research question

**How do bivariate bicycle (BB) codes perform under biased noise, compared with surface codes tailored to bias?**

- **BB codes** (Bravyi et al., IBM, *Nature* 2024) need far fewer qubits than surface codes for the same protection. They were studied mainly under unbiased circuit-level noise.
- **Surface codes under bias** are well studied (XZZX, tailored surface codes), and bias-tailored qLDPC codes exist (e.g. Roffe et al., 2023). Work on BB codes under bias may exist already, so **a literature check on arXiv comes first**.
- **Questions likely to still be open:**
  - Can BB codes be Clifford-deformed to use bias, as XZZX does for surface codes?
  - Which decoders work best under bias?
  - How much survives realistic gates that don't preserve bias?
- **Milestone before anything new:** reproduce the known results, the surface-code threshold and the gross-code error rates, locally. This also validates the toolchain.

## Phases

| Phase | Contents |
|---|---|
| **0** | **Cross-platform clod** on Windows, macOS and Linux; setup guide and start scripts; phone access through mosh + tmux (PR #7) |
| **1** | Persistent Python session, `qec_experiment`, `plot`, experiment log. First end-to-end test: learning-path step 4, the repetition-code threshold plot (`scripts/check_quantum.py` already shows it outside clod). |
| **2** | **`clod serve`**: sessions on the PC, a web UI for the phone, notifications, live experiment progress |
| **3** | `verify`, `code_params`, automatic result checks |
| **4** | `arxiv_search`, local document search, research notes, playbooks, tutor mode, interactive QEC views |
| **5** | GPU and tensor-network simulation, real hardware |

## Open decisions

- Whether to rename the project now that its purpose has changed.

## Decided

- **The phone is only a screen.** The model, agent, code and files run on the PC, and work survives disconnects. Until `clod serve` exists, the phone uses mosh + tmux.
