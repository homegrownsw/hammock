---
title: Away from your Mac
description: Remote access, pairing your phone, linking your other computers, sharing a Group with other people, and the Hammock Key.
---

Reach your panes from your iPhone or Android phone, your other computers, and other people. Everything here is off until you turn it on.

Your phones, your other computers and the people you share with all see this Mac by its name: change it in Settings ▸ Your Devices or Settings ▸ Sharing (it's one name).

## Remote access

Remote access lets your paired devices and linked computers connect to this Mac directly, encrypted, with no server of ours in between. It listens only on the networks you choose:

- **Tailscale**, from anywhere on your tailnet.
- **A local network**, by its subnet (`192.168.1.0/24` for home Wi-Fi, say), only while this Mac is on it.
- **Your own VPN** (WireGuard, OpenVPN, ZeroTier and the like), listed as a network of its own while this Mac is
  connected to it.

Every device and computer still has to be paired or linked first, and signs in with its own key.

Turn it on in Settings ▸ Remote Access: switch on **Allow paired devices to connect remotely**, then choose the networks under **Networks Hammock listens on**. Off, nothing connects to this computer and it sends your phone no notifications; computers linked with it stay linked, [out only](#linking-out-only).

**Extra addresses**, such as a DNS name, a VPN endpoint or a port forwarded from your router (`mac.example.net:7433`), go into pairing codes and links too: add one when your phone reaches this Mac at an address the Mac can't see itself. Hammock's usual port is 7433.

From the command line (or `remote-network` and `remote-address` in the [config file](/hammock/docs/reference/config/)):

```sh
hmk remote networks                      # what it can listen on (* chosen), and extra addresses
hmk remote enable tailscale
hmk remote enable 192.168.1.0/24
hmk remote address add mac.example.net
hmk remote on
```

:::caution
A network chosen by its subnet also matches any other network with the same subnet, such as a café's Wi-Fi. Anyone there still needs a paired key, but if you'd rather not take that chance, use Tailscale or another VPN of your choice.
:::

## Pairing devices

In Settings ▸ Your Devices or Remote Access, choose **Add a Device ▸ Pair a Phone…** (or File ▸ Pair a Device…) and scan the code with Hammock on your iPhone or Android phone. A code works once, for 10 minutes; while it's showing, a new one replaces it when it runs out. See [Installing on iPhone](/hammock/docs/install/iphone/) or [on Android](/hammock/docs/install/android/). On a Linux server, `hmk pair --print` prints the code in the terminal.

Your paired phones are listed with your linked computers in Settings ▸ Your Devices: **Remove…** one to cut it off, or use `hmk devices revoke ID`. What they do is in [Settings ▸ Activity](#activity), or `hmk audit`.

## Linked computers

Link your other Macs and Linux servers, and each one shows the others' Groups in its sidebar, badged with the computer they're on. You can open tabs, start agents and type in panes on any of them from whichever one you're at.

To link one, choose File ▸ Link a Computer… (⌃⌘L), or **Add a Device ▸ Link a Computer…** in Settings ▸ Your Devices. It lists the computers running Hammock it can find on your own tailnet and on the networks this Mac listens on; on a VPN, type the address. Both computers then show a six-digit code. Choose **They Match** on both only if they're the same, or **They're Different** if not. Linking turns remote access on for both (unless you [link out only](#linking-out-only)), and the new computer links with your other linked computers too.

Off Tailscale, the other computer must be linking too (Link a Computer open, or `hmk link --accept`).

From the command line, which is how you link a Linux server:

```sh
hmk link                     # computers you could link
hmk link Studio              # link one, by name or address
hmk link --accept            # on the other computer: answer it, with its code
hmk link pending             # requests waiting, with their codes
hmk link confirm 123456      # confirm one, only if the code matches the other screen
hmk link --invite            # a link to this computer, to paste on the other
hmk computers                # your linked computers
```

`hmk ls`, `hmk group new`, `hmk agent`, `hmk sessions` and `hmk resume` take `--on COMPUTER`:

```sh
hmk agent claude --on Studio --dir ~/Developer/app
```

To unlink, use **Unlink…** beside it in Settings ▸ Your Devices, or `hmk computers unlink COMPUTER`. That unlinks it from all your computers, so if one is lost or stolen, unlink it from another.

:::caution
A linked computer has full control of yours, and you of it: anything you can do in Hammock there, it can do here. Link only your own computers.
:::

### Linking out only

For a computer nothing may connect to, such as a work laptop. With remote access off there, link from it and answer **No** when it asks whether the other computer may see its Groups (or `hmk link COMPUTER --out-only`). Remote access stays off: it sees the other computer's Groups and has full control of them, and the other never connects to it, sees none of its Groups, and lists it as *connects out only*.

A computer that connects out only isn't linked with your others automatically: link it with each. Turning remote access off on a linked computer makes all its links out only; turning it on makes them two-way again. Two computers that both connect out only can't reach each other until one turns it on. A computer that connects out only can't be asked to unlink another: unlink it there too.

### Your SSH keys on linked computers

Like `ssh -A`, panes on a linked computer can use the SSH keys of the computer you're at: `git push` on your server signs with your laptop's key, which never leaves the laptop. An agent asks you before using a key from another computer, each signature is logged on both, and shared Groups never use your keys.

It's off until you turn it on, on both computers: Settings ▸ SSH ▸ **Use the SSH keys of the computer you're at**, or `ssh-agent-forwarding = true` in the config file. It applies to new panes. A computer with remote access off lends its keys, but its own panes only use its own.

## Sharing a Group with other people

You can share a Group with someone else running Hammock. It keeps running on your Mac, and shows in their sidebar. Each person has one of two roles:

- **View**: they watch the Group's panes, but can't type in them.
- **Drive**: they type in its panes and open tabs, as you can. Their agents can drive too.

:::danger
A Driver can run any command as you on your Mac. Give Drive only to people you'd hand your keyboard to.
:::

Turn on **Allow Group sharing** in Settings ▸ Sharing. Then:

1. Choose **Share Group…** from the File menu or the toolbar, or right-click a Group and choose **Share…**.
2. Click **Create Invite Link**, and send the link to the person.
3. They open it in Hammock (File ▸ Join Shared Group…, or `hmk join LINK`) and ask to join. You see their name and their key's fingerprint.
4. Let them in to view or to drive, or decline. You approve each person once per Group.

Requests also appear in Needs You on your Mac and phone. **Let Drive…** opens the app first, so you can see their key.

People you share with reach your Mac over Tailscale only, so remote access must listen on Tailscale. If they're on another tailnet, share your Mac with them in Tailscale first.

The share sheet changes anyone between **Can view** and **Can drive**, **Remove**s them, makes a **New Link** (the old one stops working), **Turn Off Link** or **Stop Sharing**. Removing someone ends their connection at once. Settings ▸ Sharing lists every Group you share, with who's in it: **Manage…** opens its share sheet, and **Stop All Sharing** ends them all.

From the command line:

```sh
hmk share app                # print the app Group's invite link
hmk share                    # who's in your shared Groups, and who's asking to join
hmk approve ID drive         # or view, or decline
hmk unshare app              # stop sharing it
hmk leave GROUP              # leave a Group someone shared with you
```

## Screen sharing

Your phone and your other Macs can also see and control this Mac's whole screen, say for a macOS prompt an agent is stuck behind. Turn it on in Settings ▸ Remote Access ▸ Screen Sharing. See [Screen sharing](/hammock/docs/screen-sharing/).

## The Hammock Key

The Hammock Key is an SSH key kept in your Mac's Secure Enclave. It never leaves the Mac, and signs only when you approve, with Touch ID on the Mac, Face ID on your iPhone, or your fingerprint, face or screen lock on Android. Use it for `ssh`, `git push` and signing commits, so nothing on your Mac, an agent included, can use it without you.

Create it in Hammock ▸ Settings ▸ SSH, with **Create Hammock Key…**, or:

```sh
hmk key create               # asks for Touch ID
hmk key pub                  # print its public key
hmk key copy-id me@mac.example.net   # add it to a server's authorized_keys
```

Settings ▸ SSH also has **Add to GitHub…** and **Copy to a Server…**. You can approve a signature once, or for a while in that pane (up to 10 minutes, or 5 for an agent).

### Approving for longer

When the same kind of request keeps coming, say an agent's `git fetch` and `git push`, approve it for longer: choose a length (1, 8 or 24 hours) from **Allow** on the Mac's prompt, or tap **Approve for 1 Hour** on your phone (its arrow picks 8 or 24 hours). Until then the Hammock Key signs that kind of request without asking, for the agents in that Group (or your own programs there, if one of them asked). A kind is an SSH login as one user (`git`, say), or git signing. For logins as `git` and git signing you can also choose **Always**, which lasts until you end it. The length you choose last is the one offered next time. In a Group shared with someone who can drive it, every request asks.

A login is all the key signs, not what's done after it: allowing SSH logins as `git` lets those agents push, too, to any repository the key can reach. Each signature is still in [Activity](#activity).

Settings ▸ SSH ▸ **Allowed Without Asking** lists what's allowed and until when; **End** stops it. Or run `hmk key` to list them and `hmk key end RULE` (or `all`).

To approve from your phone, allow it under **Who Can Approve**, or with `hmk key allow DEVICE`. Requests then reach it as a notification.

`ssh` and `git` in Hammock's panes go through Hammock's own SSH agent. It passes requests on to your usual agent (1Password's, say) and adds the Hammock Key: at your Mac, your usual keys come first and the Hammock Key last; while you're away, the Hammock Key comes first, so you can approve it on your phone. Git signs commits with your usual key, and with the Hammock Key when that can't sign. If your `~/.ssh/config` sends ssh straight to another agent, run `hmk ssh setup` to check, and `hmk ssh setup --apply` to fix it for Hammock's panes only. Settings ▸ SSH ▸ SSH in Hammock's Panes does the same.

To have Hammock's panes try the Hammock Key before your usual keys (and git sign with it), or to keep it but stop them using it, change **Use the Hammock Key** in Settings ▸ SSH, or run `hmk key use first` or `hmk key use off`.

See [Permissions](/hammock/docs/permissions/#touch-id-and-the-hammock-key) for Touch ID.

## Activity

Settings ▸ Activity lists what was done through Hammock, newest first: by you, your devices (phones and linked computers), guests and agents, with the permissions asked and given, and failed sign-ins under **Security**. Pick one to see only theirs. `hmk audit` prints the same.

## What keeps this safe

- **Pinned keys.** Every device and computer signs in with the key recorded when it was paired or linked, over TLS pinned to this Mac's certificate.
- **You, not your agents.** Pairing, linking, sharing, turning on remote access and answering permission requests happen directly only in the Hammock app. Asked from anywhere else, such as `hmk`, they wait for you to allow them on your Mac or phone. Agents are refused them outright.
- **Webhooks.** An [automation's webhook](/hammock/docs/automations/#webhooks) is the only thing on the listener that answers without signing in: only to a `POST` with its secret, and only to start that automation.
- **The audit log.** What paired devices, linked computers, guests and agents do is logged: [Settings ▸ Activity](#activity), or `hmk audit`.

Agents, and anything else running as you, could in the end do what you can. For a real boundary around an agent, use its own sandbox.

Found a security problem? Please report it privately: see [Reporting issues](/hammock/docs/reporting-issues/).
