# In-app purchases

Settings ▸ Tip Jar (`apple/iOS/Hammock/TipJar.swift`) sells tips: consumable in-app purchases. As a thank-you, any tip unlocks the alternate app icons (Settings ▸ App
Icon, `scripts/app-icons`); so does signing in with GitHub as a sponsor of homegrownsw (`GitHubSponsor.swift`).
deliver can't create them, so they're set up by hand in App Store Connect (Hammock ▸ Monetization ▸ In-App
Purchases), each as a **Consumable** with these product IDs, which the app asks for:

| Product ID                           | Reference name | Display name | Description           | Price (USD) |
|--------------------------------------|----------------|--------------|-----------------------|-------|
| `com.homegrownsw.hammock.tip.small`  | Small Tip      | Small Tip    | A small thank-you.    | 1.99  |
| `com.homegrownsw.hammock.tip.medium` | Medium Tip     | Medium Tip   | A kind thank-you.     | 4.99  |
| `com.homegrownsw.hammock.tip.large`  | Large Tip      | Large Tip    | A generous thank-you. | 9.99  |

Prices are set in US dollars (United States as the base region), Apple converting the rest; each is on sale in all
175 countries and regions, with English (U.K.) and English (U.S.) names. The app shows them cheapest first, with App Store Connect's names, descriptions and local prices. A product
missing there is left out; with none, the screen says tips aren't available.

- **Before selling any:** the Paid Apps agreement, banking and tax, in Business.
- **Each needs App Review's screenshot and notes.** `just appstore-iap-screenshot` takes the screenshot
  (Settings ▸ Tip Jar in the demo, 1320 x 2868) into `in-app-purchases/review-iphone69.png`: the same one for all
  three. The notes for each: "An optional tip that supports the app's development. As a thank-you, any tip also
  unlocks alternate app icons in Settings ▸ App Icon. Find it in Settings ▸ Tip Jar (Settings is the last tab)."
  The first ones are reviewed with a new app version: add them on the version's page, under In-App Purchases,
  before submitting it.
- **Unlocking the icons for good from a consumable:** finished tips stay in the App Store's history
  (`SKIncludeConsumableInAppPurchaseHistory` in Info.plist), so a reinstall or another device unlocks them again
  without a Restore button.
- **GitHub sponsors** (guideline 3.1.3(b), multiplatform services) may unlock what they paid for elsewhere because
  a tip unlocks the same in the app. The app must never point anyone to GitHub to pay: no Sponsors link, prices
  or "sponsor us" anywhere in the iPhone app. The sign-in needs the GitHub OAuth app's client ID in
  `HMK_GITHUB_CLIENT_ID` (apple/iOS/Config/Hammock.xcconfig): an OAuth app owned by homegrownsw, with **Enable
  Device Flow** ticked (its callback URL is unused). Without one, the sign-in isn't shown.
- **Testing:** running from Xcode uses `apple/iOS/Config/Tips.storekit` (the Hammock scheme's StoreKit
  configuration), no App Store Connect needed; keep it in step with the table. A TestFlight build buys them for
  real in the sandbox, free.
- **App Privacy:** nothing to add (app-privacy.md says why).
