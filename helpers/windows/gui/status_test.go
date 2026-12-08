package main

import "testing"

func TestStatus(t *testing.T) {
	var s Status
	for _, l := range []string{
		"10:00:00 looking for the tablet... plug in the USB cable",
		"Type the 6-digit code shown on the tablet:",
	} {
		s.Handle(l)
	}
	if s.State != Pairing {
		t.Fatal("want pairing, got", s.Title())
	}
	s.Handle("10:00:01 connected over USB cable")
	s.Handle("10:00:01 quality: 30 fps, 4000 kbit/s")
	s.Handle("10:00:03 backup link ready over Wi-Fi 192.168.7.69")
	if s.Title() != "Connected over USB cable" || s.Backup != "Wi-Fi 192.168.7.69" {
		t.Fatal(s.Title(), s.Backup)
	}
	s.Handle("10:00:09 lost the USB link - switched to Wi-Fi 192.168.7.69")
	if s.How != "Wi-Fi 192.168.7.69" || s.Backup != "" {
		t.Fatal(s.How, s.Backup)
	}
	s.Handle("10:00:10 connection lost - reconnecting (the extra screen stays)")
	if s.State != Reconnecting {
		t.Fatal(s.Title())
	}
}
