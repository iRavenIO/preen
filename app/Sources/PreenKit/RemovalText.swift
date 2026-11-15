import Foundation

/// The words around the choice to delete permanently.
public enum RemovalText {
    public static let trashChoice = "Move to Trash"
    public static let permanentChoice = "Delete permanently"

    /// Under the choice: what it changes and what it never changes.
    public static let explanation = "Delete permanently skips the Trash for the kinds Preen allows. Caches and logs are always deleted. Items that may hold documents, shared or name-matched app parts, apps that need the Finder or an administrator, system files and startup items still go to the Trash."

    /// Under the title of a real permanent confirmation.
    public static let cannotBeUndone = "This cannot be undone. The Trash keeps no copy."

    /// On a card of an item that always goes to the Trash.
    public static let neverAutoStillTrash = "It goes to the Trash even though you chose Delete permanently."

    /// On a row that the choice would delete for good.
    public static let rowForGood = "Deleted for good"
}
