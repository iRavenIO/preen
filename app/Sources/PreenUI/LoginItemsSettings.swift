import ServiceManagement

/// The one place the app uses service management: it opens the Login Items
/// page of System Settings. It registers nothing and changes nothing.
/// app/Tools/check-sources.sh allows this one call in this one file.
enum LoginItemsSettings {
    static func openPage() {
        SMAppService.openSystemSettingsLoginItems()
    }
}
