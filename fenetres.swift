// Fenêtres de l'application vues par macOS : elle interdit les captures de son contenu, une photo d'écran ne la montre pas.
import CoreGraphics
import Foundation
let list = CGWindowListCopyWindowInfo([.optionAll], kCGNullWindowID) as! [[String: Any]]
var visible = 0
for w in list where (w[kCGWindowOwnerName as String] as? String ?? "").contains("Heichal") {
  let b = w[kCGWindowBounds as String] as! [String: Any]
  let on = w[kCGWindowIsOnscreen as String] as? Bool ?? false
  let layer = w[kCGWindowLayer as String] as? Int ?? -1
  let width = (b["Width"] as! NSNumber).intValue, height = (b["Height"] as! NSNumber).intValue
  print("fenêtre \(width)x\(height) couche=\(layer) visible=\(on) partage=\(w[kCGWindowSharingState as String] ?? "?")")
  if on && layer == 0 && width > 400 && height > 300 { visible += 1 }
}
print("fenêtres principales visibles : \(visible)")
if visible == 0 { print("::error::aucune fenêtre visible"); exit(1) }
