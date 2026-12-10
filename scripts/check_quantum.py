"""Check the quantum computing setup and run a first error-correction experiment.

Simulates a repetition code (the simplest quantum error-correcting code) with Stim, decodes it
with PyMatching, and prints how often the protected (logical) bit is lost for different physical
error rates. Longer codes (bigger distance) should do better at low error rates. That crossover
is the "threshold", the central idea of quantum error correction.

Run:  python scripts/check_quantum.py [--plot threshold.png]
"""

import argparse
import importlib
import platform
import sys
import time

PACKAGES = ["stim", "sinter", "pymatching", "ldpc", "qiskit", "qiskit_aer", "numpy", "matplotlib"]


def check_packages() -> bool:
    ok = True
    for name in PACKAGES:
        try:
            mod = importlib.import_module(name)
            print(f"  {name:<11} {getattr(mod, '__version__', '?')}")
        except Exception as e:  # noqa: BLE001 - report any import problem
            print(f"  {name:<11} MISSING ({e.__class__.__name__}: {e})")
            ok = False
    return ok


def logical_error_rate(distance: int, p: float, shots: int) -> float:
    import pymatching
    import stim

    circuit = stim.Circuit.generated(
        "repetition_code:memory",
        distance=distance,
        rounds=distance,
        after_clifford_depolarization=p,
        before_measure_flip_probability=p,
        after_reset_flip_probability=p,
    )
    sampler = circuit.compile_detector_sampler()
    detections, flips = sampler.sample(shots, separate_observables=True)
    matcher = pymatching.Matching.from_detector_error_model(circuit.detector_error_model(decompose_errors=True))
    predicted = matcher.decode_batch(detections)
    return float((predicted[:, 0] != flips[:, 0]).mean())


def bell_state() -> dict:
    from qiskit import QuantumCircuit
    from qiskit_aer import AerSimulator

    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    qc.measure_all()
    return AerSimulator().run(qc, shots=1000).result().get_counts()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--plot", help="save the threshold plot to this file (e.g. threshold.png)")
    parser.add_argument("--shots", type=int, default=20000)
    args = parser.parse_args()

    print(f"Python {platform.python_version()} on {platform.system()} {platform.machine()}")
    print("Packages:")
    if not check_packages():
        print("\nSome packages are missing; see docs/SETUP.md.")
        return 1

    counts = bell_state()
    print(f"\nQiskit Aer, Bell state (expect only 00 and 11, about half each): {dict(sorted(counts.items()))}")

    distances = [3, 5, 7]
    rates = [0.02, 0.05, 0.1, 0.15, 0.2]
    print(f"\nRepetition code memory, {args.shots} shots per point (Stim + PyMatching):")
    print("  physical p " + "".join(f"   d={d:<6}" for d in distances))
    start = time.time()
    table = {}
    for p in rates:
        row = [logical_error_rate(d, p, args.shots) for d in distances]
        table[p] = row
        print(f"  {p:<10} " + "".join(f"   {r:<8.4f}" for r in row))
    print(f"  ({time.time() - start:.1f}s)")
    print("At low p the logical error rate falls as the distance grows: error correction helps.")
    print("At high p it rises instead: above the threshold, more qubits make things worse.")

    if args.plot:
        import matplotlib

        matplotlib.use("Agg")
        import matplotlib.pyplot as plt

        fig, ax = plt.subplots(figsize=(6, 4))
        for i, d in enumerate(distances):
            ax.plot(rates, [max(table[p][i], 1 / args.shots) for p in rates], marker="o", label=f"distance {d}")
        ax.set_xlabel("physical error rate p")
        ax.set_ylabel("logical error rate")
        ax.set_yscale("log")
        ax.set_title("Repetition code: logical vs physical error rate")
        ax.grid(True, which="both", alpha=0.3)
        ax.legend()
        fig.tight_layout()
        fig.savefig(args.plot, dpi=150)
        print(f"\nPlot saved to {args.plot}")
    print("\nQuantum setup OK.")
    return 0


if __name__ == "__main__":  # required on Windows, where worker processes re-import this file
    sys.exit(main())
