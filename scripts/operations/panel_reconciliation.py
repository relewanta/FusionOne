"""Compare explicit Fusion-owned remote references with a complete Panel inventory.

No network or database access and no mutation. Identifiers stay with the caller;
independent Panel users are counted but are never imported or modified.
"""
from collections import Counter


def reconcile_owned(fusion_refs, panel_refs, *, inventory_complete):
    if inventory_complete is not True:
        raise ValueError('complete Panel inventory required')
    fusion = list(fusion_refs)
    panel = list(panel_refs)
    if any(not isinstance(v, str) or not v.strip() or v != v.strip() for v in fusion + panel):
        raise ValueError('nonempty canonical references required')
    panel_counts = Counter(panel)
    fusion_counts = Counter(fusion)
    missing = sum(count for ref, count in fusion_counts.items() if panel_counts[ref] == 0)
    ambiguous = sum(count for ref, count in fusion_counts.items() if panel_counts[ref] > 1 or count > 1)
    independent = sum(count for ref, count in panel_counts.items() if ref not in fusion_counts)
    return {
        'linked_count': len(fusion),
        'missing_links': missing,
        'ambiguous_links': ambiguous,
        'independent_panel_users': independent,
        'result': 'UNVERIFIED_NO_LINKS' if not fusion else ('MISMATCH' if missing or ambiguous else 'MATCHED'),
    }
