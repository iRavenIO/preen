import Foundation

/// The words around the choice to delete permanently.
public enum RemovalText {
    public static let trashChoice = "Move to Trash"
    public static let permanentChoice = "Delete Permanently"

    /// Beside the choice while Delete Permanently is chosen. The longer list of what still goes to the Trash is its tooltip,
    /// and the next step shows it item by item.
    public static let explanation = "Skips the Trash where Preen allows it."

    /// Beside the choice while Move to Trash is chosen.
    public static let trashExplanation = "You can put them back from the Trash."

    /// The one line beside the choice. Caches are deleted and tools remove their own items whatever is chosen, so the
    /// promise of the Trash stands only when every selected item goes there; otherwise nothing is said.
    public static func explanation(permanent: Bool, selected: [ItemBody]) -> String? {
        if permanent { return explanation }
        return !selected.isEmpty && selected.allSatisfy { $0.remove == "trash" } ? trashExplanation : nil
    }

    /// The tooltip of the choice: every kind that still goes to the Trash.
    public static let explanationDetail = "Caches and logs are always deleted. Items that may hold documents, shared or name-matched app parts, apps that need the Finder or an administrator, system files and startup items still go to the Trash."

    /// Under the main button while the choice is on.
    public static let buttonCaption = "Delete Permanently is on"

    /// Under the title of a real permanent confirmation.
    public static let cannotBeUndone = "This cannot be undone. The Trash keeps no copy."

    /// On a card of an item that always goes to the Trash.
    public static let neverAutoStillTrash = "It goes to the Trash even though you chose Delete Permanently."

    /// On a row that the choice would delete permanently.
    public static let rowForGood = "Deleted permanently"
}
