---
title: Install on iPhone
description: Get the iPhone app from TestFlight, pair it with your Mac and turn on notifications.
---

Hammock for iPhone shows the workspace on your Mac (or a Linux server running Hammock), live. It needs **iOS 26 or
later**, and pairs with your own computer directly, with no account.

## Get the app

The iPhone app is in beta on **TestFlight**, open to anyone: on your iPhone, open
[the public TestFlight link](https://testflight.apple.com/join/sxdESS64), install TestFlight from the App Store if
it asks, then install Hammock.

## Pair with your Mac

1. On the Mac, open Hammock ▸ Settings ▸ Your Devices and choose **Add a Device ▸ Pair a Phone…** (or File ▸ Pair a
   Device…).
2. If remote access is off, turn it on, and choose the networks your iPhone will reach the Mac on (see
   [below](#networks)). They're in Settings ▸ Remote Access after that.
3. The Mac shows a code. It works once, for 10 minutes.
4. On the iPhone, open Hammock and scan the code, or paste its link and tap **Pair**.

If you open a pairing link outside the app, only pair if you've just asked that computer for a code.

### More than one computer

To pair another Mac, or a Linux server, tap **Add Computer** in the **Devices** tab. On a server, `hmk pair` prints
the code in the terminal ([Linux](/hammock/docs/install/linux/#pair-your-phone)). Remove a paired iPhone in the
Mac's Settings ▸ Your Devices.

## Networks

Your iPhone reaches your Mac only on the networks you chose in step 2:

- **Tailscale** works from anywhere. Install it on the Mac and the iPhone, signed in to the same tailnet.
- **A local network**, such as your home Wi-Fi, works while the iPhone is on it, not when you're out.
- **Your own VPN** (WireGuard, OpenVPN, ZeroTier and the like) works while the iPhone is connected to it.

If the iPhone can't connect, check it's on one of those, with the VPN app on. [Remote access](/hammock/docs/remote/#remote-access)
has the rest: VPNs, DNS names and forwarded ports, and choosing networks with `hmk`.

## Notifications

When an agent needs you while you're away from your Mac, the Mac sends a notification to your iPhone, encrypted so
only your iPhone can read it.

1. Allow notifications when Hammock asks, or later in the iPhone's Settings.
2. Open the app once while it's connected to your Mac, so the Mac learns where to send them.

Choose which you get in the app's **Settings** tab, under **Notify Me When**.

Next: [using the iPhone app](/hammock/docs/iphone/).
