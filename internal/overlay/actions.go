package overlay

import "fmt"

// The one list of actions (PRD Fase 12c): the tray menu and the menu that
// opens with a right click on the character are both built from it, so they
// cannot drift apart. Each action says where it appears.

// Action is one entry of the shared list.
type Action struct {
	MenuItem
	Tray  bool // shown in the tray menu
	Quick bool // shown in the right-click menu on the character
}

// Actions is the list, in menu order, for the given state of the menu. Items
// that do not apply (the focus timer before it exists, watering with the game
// off, "matikan" when do-not-disturb is off) are left out.
func Actions(i MenuInfo) []Action {
	both := func(it MenuItem) Action { return Action{MenuItem: it, Tray: true, Quick: true} }
	tray := func(it MenuItem) Action { return Action{MenuItem: it, Tray: true} }
	char := "Sembunyikan karakter"
	if !i.CharacterShown {
		char = "Tampilkan karakter"
	}
	out := []Action{
		tray(MenuItem{ID: CmdPause, Text: MenuPause, Checked: i.Paused}),
		tray(MenuItem{ID: CmdWorklogBubbles, Text: "Pengingat worklog di layar", Checked: i.WorklogBubbles}),
		tray(MenuItem{ID: CmdProjects, Text: "Catat proyek editor", Checked: i.Projects}),
		tray(MenuItem{ID: CmdDomains, Text: "Catat domain situs", Checked: i.Domains}),
		tray(MenuItem{ID: CmdAlwaysVisible, Text: "Karakter selalu tampil", Checked: i.CharacterAlways}),
		tray(bubbleSizeItem(i)),
		tray(MenuItem{ID: CmdCopyToken, Text: "Salin token ekstensi browser"}),
		both(MenuItem{ID: CmdWriteWorklog, Text: "Tulis worklog…"}),
		both(MenuItem{ID: CmdWriteOvertime, Text: "Catat lembur…"}),
		both(MenuItem{ID: CmdCalendar, Text: "Kalender worklog…"}),
		tray(MenuItem{ID: CmdClipboard, Text: "Tulis worklog dari clipboard"}),
		tray(MenuItem{ID: CmdMuteWorklog, Text: "Senyapkan worklog hari ini"}),
		both(MenuItem{ID: CmdStatus, Text: "Status…"}),
		Action{MenuItem: MenuItem{ID: CmdMoveKeys, Text: "Pindahkan dengan keyboard…"}, Quick: true},
		tray(MenuItem{Text: "Posisi", Sub: positionItems()}),
	}
	if i.Privacy.Show {
		out = append(out, tray(MenuItem{Text: "Privasi", Sub: privacyItems(i.Privacy)}))
	}
	if i.Music.Show {
		out = append(out, tray(MenuItem{Text: "Musik", Sub: musicItems(i.Music)}))
	}
	if i.GameOn {
		out = append(out, both(MenuItem{ID: CmdWater, Text: "Siram"}))
	}
	if i.FocusAvailable {
		out = append(out, both(MenuItem{ID: CmdFocus, Text: "Fokus…"}))
	}
	if i.FocusRunning {
		out = append(out, both(MenuItem{ID: CmdFocusCancel, Text: "Batalkan fokus", Checked: true}))
	}
	out = append(out,
		both(MenuItem{ID: CmdDND30, Text: "Jangan ganggu 30 menit"}),
		tray(MenuItem{ID: CmdDND60, Text: "Jangan ganggu 1 jam"}),
		tray(MenuItem{ID: CmdDNDTomorrow, Text: "Jangan ganggu sampai besok"}),
	)
	if i.DNDUntil != "" {
		out = append(out, both(MenuItem{ID: CmdDNDOff, Text: "Matikan jangan ganggu (sampai " + i.DNDUntil + ")", Checked: true}))
	}
	return append(out, both(MenuItem{ID: CmdCharacter, Text: char}))
}

// TrayMenu builds the tray menu (PRD 8.4).
func TrayMenu(i MenuInfo) []MenuItem {
	items := []MenuItem{{Text: i.Status, Grayed: true}}
	if i.Queued > 0 {
		items = append(items, MenuItem{Text: fmt.Sprintf("%d catatan worklog menunggu sinkron", i.Queued), Grayed: true})
	}
	items = append(items, MenuItem{Sep: true})
	if i.AutostartAvail {
		items = append(items, MenuItem{ID: CmdAutostart, Text: "Jalankan saat Windows nyala", Checked: i.AutostartOn})
		if i.AutostartStale {
			items = append(items, MenuItem{ID: CmdAutostartFix, Text: "Perbarui path autostart (exe sudah pindah)"})
		}
	}
	for _, a := range Actions(i) {
		if a.Tray {
			items = append(items, a.MenuItem)
		}
	}
	return append(items,
		MenuItem{Sep: true},
		MenuItem{ID: CmdLog, Text: MenuLog, Grayed: !i.HasLog},
		MenuItem{ID: CmdConfigDir, Text: "Buka folder konfigurasi", Grayed: !i.HasConfigDir},
		MenuItem{ID: CmdQuit, Text: MenuQuit},
	)
}

// QuickMenu is the menu of a right click on the character.
func QuickMenu(i MenuInfo) []MenuItem {
	var items []MenuItem
	for _, a := range Actions(i) {
		if a.Quick {
			items = append(items, a.MenuItem)
		}
	}
	return items
}

// bubbleSizeItem is the tray entry for the bubble size: it shows the default,
// or the chosen size with a click that goes back to the default.
func bubbleSizeItem(i MenuInfo) MenuItem {
	if i.BubbleSize == "" {
		return MenuItem{ID: CmdBubbleSize, Text: "Ukuran bubble: bawaan", Checked: true, Grayed: true}
	}
	return MenuItem{ID: CmdBubbleSize, Text: "Ukuran bubble: " + i.BubbleSize + " (kembalikan ke bawaan)"}
}

// positionItems is the submenu "Posisi" of the tray menu (Fase 19): the corners, the
// middle of the bottom, the next monitor, the keyboard mode and the way back to the default.
func positionItems() []MenuItem {
	return []MenuItem{
		{ID: CmdPosBR, Text: "Kanan bawah"},
		{ID: CmdPosBL, Text: "Kiri bawah"},
		{ID: CmdPosTR, Text: "Kanan atas"},
		{ID: CmdPosTL, Text: "Kiri atas"},
		{ID: CmdPosBC, Text: "Tengah bawah"},
		{Sep: true},
		{ID: CmdMonitorNext, Text: "Monitor berikutnya"},
		{ID: CmdMoveKeys, Text: "Pindahkan dengan keyboard…"},
		{ID: CmdPosReset, Text: "Kembalikan ke bawaan"},
	}
}

// privacyItems is the submenu "Privasi" of the tray menu (Fase 21).
func privacyItems(m PrivacyMenu) []MenuItem {
	check := func(cur, v string) bool { return cur == v }
	apps := []MenuItem{{Text: "Belum ada aplikasi", Grayed: true}}
	if len(m.Apps) > 0 {
		apps = apps[:0]
		for i, a := range m.Apps {
			apps = append(apps, MenuItem{ID: CmdPrivApp0 + i, Text: a.Name, Checked: a.On})
		}
	}
	items := []MenuItem{
		{Text: m.Status, Grayed: true},
		{ID: CmdPrivEnabled, Text: "Tirai aktif", Checked: m.Enabled},
		{ID: CmdPrivPause, Text: "Matikan tirai sampai saya nyalakan lagi", Checked: m.Paused, Grayed: !m.Enabled},
		{Sep: true},
		{Text: "Gaya", Sub: []MenuItem{
			{ID: CmdPrivStyleFrost, Text: "Frost (kaca buram)", Checked: true},
			{Text: "Acrylic (belum tersedia)", Grayed: true},
		}},
		{Text: "Tampilan", Sub: []MenuItem{
			{ID: CmdPrivLookAurora, Text: "Aurora", Checked: check(m.Look, "aurora")},
			{ID: CmdPrivLookMono, Text: "Mono", Checked: check(m.Look, "mono")},
			{ID: CmdPrivLookNoir, Text: "Noir", Checked: check(m.Look, "noir")},
		}},
		{Text: "Zona", Sub: []MenuItem{
			{ID: CmdPrivZoneAll, Text: "Seluruh jendela", Checked: check(m.Zone, "all")},
			{ID: CmdPrivZoneList, Text: "Daftar chat saja", Checked: check(m.Zone, "list")},
			{ID: CmdPrivZoneChat, Text: "Isi chat saja", Checked: check(m.Zone, "chat")},
		}},
		{Text: "Cara membuka", Sub: []MenuItem{
			{ID: CmdPrivRevealHover, Text: "Arahkan kursor", Checked: check(m.Reveal, "hover")},
			{ID: CmdPrivRevealClick, Text: "Klik tirai", Checked: check(m.Reveal, "click")},
			{ID: CmdPrivRevealHotkey, Text: "Tombol pintas saja", Checked: check(m.Reveal, "hotkey")},
		}},
		{Text: "Aplikasi", Sub: apps},
		{ID: CmdPrivAdd, Text: "Tambahkan aplikasi di depan (3 detik)"},
		{ID: CmdPrivCalibrate, Text: "Atur daftar chat…", Grayed: !m.Enabled},
	}
	if m.HotkeyBroken {
		items = append(items, MenuItem{Text: "Tombol pintas tidak terpasang (dipakai aplikasi lain)", Grayed: true})
	}
	return items
}

// musicItems is the submenu "Musik" of the tray menu (Fase 22, 22d).
func musicItems(m MusicMenu) []MenuItem {
	connect, closeText := "Sambungkan Tunas ke Spotify", "Putuskan dari Spotify"
	if m.NeedLogin {
		connect = "Masuk Spotify…"
	}
	head := m.Status
	if m.Conn != "" {
		head = m.Conn // the icon and the text, not a colour alone
	}
	return []MenuItem{
		{Text: head, Grayed: true},
		{ID: CmdMusicConnect, Text: connect, Grayed: m.Running && !m.NeedLogin},
		{ID: CmdMusicClose, Text: closeText, Grayed: !m.Running},
		{Sep: true},
		{ID: CmdMusicNow, Text: "Sedang diputar", Grayed: !m.Ready},
		{ID: CmdMusicPanel, Text: "Buka panel musik"},
		{ID: CmdMusicSearch, Text: "Cari lagu…"},
		{ID: CmdMusicContinue, Text: "Lanjutkan musik di Tunas", Grayed: !m.Ready},
		{Sep: true},
		{ID: CmdMusicToggle, Text: "Putar / jeda", Grayed: !m.Ready},
		{ID: CmdMusicNext, Text: "Berikutnya", Grayed: !m.Ready},
		{ID: CmdMusicPrev, Text: "Sebelumnya", Grayed: !m.Ready},
		{Sep: true},
		{ID: CmdMusicAnnounce, Text: "Pengumuman lagu", Checked: m.Announce},
		{ID: CmdMusicArtwork, Text: "Sampul", Checked: m.Artwork},
		{ID: CmdMusicWindow, Text: "Tampilkan jendela pemutar (untuk satu klik)", Checked: m.WindowOn, Grayed: !m.Running},
	}
}
