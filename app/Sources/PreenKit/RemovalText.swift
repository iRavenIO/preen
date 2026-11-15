import Foundation

/// The words around the choice to delete permanently.
public enum RemovalText {
    public static let trashChoice = "Move to Trash"
    public static let permanentChoice = "Delete Permanently"

    /// Under the choice: one line. The longer list of what still goes to the Trash is its tooltip.
    public static let explanation = "Skips the Trash where Preen allows it. The next step shows what still goes to the Trash."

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
