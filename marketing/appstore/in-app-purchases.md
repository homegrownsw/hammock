# In-app purchases

Settings ▸ Tip Jar (`apple/iOS/Hammock/TipJar.swift`) sells tips: consumable in-app purchases that unlock nothing.
deliver can't create them, so they're set up by hand in App Store Connect (Hammock ▸ Monetization ▸ In-App
Purchases), each as a **Consumable** with these product IDs, which the app asks for:

| Product ID                           | Reference name | Display name | Description           | Price |
|--------------------------------------|----------------|--------------|-----------------------|-------|
| `com.homegrownsw.hammock.tip.small`  | Small Tip      | Small Tip    | A small thank-you.    | 1.99  |
| `com.homegrownsw.hammock.tip.medium` | Medium Tip     | Medium Tip   | A kind thank-you.     | 4.99  |
| `com.homegrownsw.hammock.tip.large`  | Large Tip      | Large Tip    | A generous thank-you. | 9.99  |

The app shows them cheapest first, with App Store Connect's names, descriptions and local prices. A product
missing there is left out; with none, the screen says tips aren't available.

- **Before selling any:** the Paid Apps agreement, banking and tax, in Business.
- **Each needs App Review's screenshot** (of Settings ▸ Tip Jar: `HMK_DEBUG_TIPS=1`, docs/debug-hooks.md) and
  review notes ("A tip that unlocks nothing."). The first ones are reviewed with a new app version: add them on the
  version's page, under In-App Purchases, before submitting it.
- **Testing:** running from Xcode uses `apple/iOS/Config/Tips.storekit` (the Hammock scheme's StoreKit
  configuration), no App Store Connect needed; keep it in step with the table. A TestFlight build buys them for
  real in the sandbox, free.
- **App Privacy:** nothing to add. StoreKit handles the payment, and Hammock keeps only a count of tips, on the
  iPhone.
