package main

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"math"
	"os/exec"
	"strings"
)

func playAudioFileAsync(path string) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return
	}
	go func() {
		candidates := [][]string{
			{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", clean},
			{"mpv", "--no-video", "--really-quiet", clean},
			{"mplayer", "-really-quiet", clean},
		}
		for _, args := range candidates {
			if bin, err := exec.LookPath(args[0]); err == nil && bin != "" {
				_ = exec.Command(bin, args[1:]...).Run()
				return
			}
		}
	}()
}

func buildPCM16Wav(sampleRate uint32, samples []int16) []byte {
	numChannels := uint16(1)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(numChannels) * uint32(bitsPerSample) / 8
	blockAlign := numChannels * (bitsPerSample / 8)
	dataSize := uint32(len(samples) * 2)
	chunkSize := 36 + dataSize

	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	buf[4] = byte(chunkSize)
	buf[5] = byte(chunkSize >> 8)
	buf[6] = byte(chunkSize >> 16)
	buf[7] = byte(chunkSize >> 24)
	copy(buf[8:12], "WAVE")

	copy(buf[12:16], "fmt ")
	buf[16], buf[17], buf[18], buf[19] = 16, 0, 0, 0
	buf[20], buf[21] = 1, 0
	buf[22] = byte(numChannels)
	buf[23] = byte(numChannels >> 8)
	buf[24] = byte(sampleRate)
	buf[25] = byte(sampleRate >> 8)
	buf[26] = byte(sampleRate >> 16)
	buf[27] = byte(sampleRate >> 24)
	buf[28] = byte(byteRate)
	buf[29] = byte(byteRate >> 8)
	buf[30] = byte(byteRate >> 16)
	buf[31] = byte(byteRate >> 24)
	buf[32] = byte(blockAlign)
	buf[33] = byte(blockAlign >> 8)
	buf[34] = byte(bitsPerSample)
	buf[35] = byte(bitsPerSample >> 8)

	copy(buf[36:40], "data")
	buf[40] = byte(dataSize)
	buf[41] = byte(dataSize >> 8)
	buf[42] = byte(dataSize >> 16)
	buf[43] = byte(dataSize >> 24)

	for i, v := range samples {
		off := 44 + i*2
		buf[off] = byte(v)
		buf[off+1] = byte(v >> 8)
	}
	return buf
}

func generateBeep(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		log.Logf("WARN", "audio device not ready; skipping beep synthesis")
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	numSamples := int(sampleRate) / 25
	samples := make([]int16, numSamples)
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		env := 1.0 - (float64(i) / float64(numSamples))
		val := math.Sin(2.0*math.Pi*980.0*t) * env * 6000.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized beep sound (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateSiren(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	numSamples := int(sampleRate) * 11 / 10
	samples := make([]int16, numSamples)
	phase := 0.0
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		sweep := 0.5 - 0.5*math.Cos(2.0*math.Pi*1.82*t)
		freq := 620.0 + 660.0*sweep
		phase += 2.0 * math.Pi * freq / float64(sampleRate)
		env := 1.0
		if i < 600 {
			env = float64(i) / 600.0
		} else if numSamples-i < 1200 {
			env = float64(numSamples-i) / 1200.0
		}
		val := (0.75*math.Sin(phase) + 0.25*math.Sin(2.0*phase)) * env * 11500.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for siren")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for siren")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized emergency siren (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateLowBatTone(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Three short descending power-down pulses: 740Hz -> 554.37Hz -> 392Hz (~0.68s total)
	numSamples := int(sampleRate) * 68 / 100
	samples := make([]int16, numSamples)
	freqs := []float64{740.0, 554.37, 392.0}
	segLen := numSamples / 3
	for i := 0; i < numSamples; i++ {
		seg := i / segLen
		if seg > 2 {
			seg = 2
		}
		posInSeg := i % segLen
		activeLen := segLen * 72 / 100
		if posInSeg >= activeLen {
			samples[i] = 0
			continue
		}
		t := float64(i) / float64(sampleRate)
		env := 1.0
		if posInSeg < 220 {
			env = float64(posInSeg) / 220.0
		} else if activeLen-posInSeg < 440 {
			env = float64(activeLen-posInSeg) / 440.0
		}
		f := freqs[seg]
		val := (0.72*math.Sin(2.0*math.Pi*f*t) + 0.28*math.Sin(4.0*math.Pi*f*t)) * env * 9500.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for low-battery tone")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for low-battery tone")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized low-battery descending tone (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateParanormalTone(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Atmospheric 2.1s creepy horror synth:
	// 1) Low 62Hz/65.5Hz beating sub-bass drone
	// 2) Eerie descending theremin/tritone wail with tremolo & FM harmonic shimmer
	// 3) Sparse Geiger/CRT static ticks
	durSec := 2.10
	numSamples := int(float64(sampleRate) * durSec)
	samples := make([]int16, numSamples)
	pSub1, pSub2, pLead, pTritone, pMod := 0.0, 0.0, 0.0, 0.0, 0.0
	rng := uint32(0x5EED1987)

	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		prog := t / durSec

		// Master fade-in / spooky tail fade-out
		env := 1.0
		if t < 0.14 {
			env = t / 0.14
		} else if durSec-t < 0.42 {
			env = (durSec - t) / 0.42
		}

		// Sub-bass dread drone with 3.5Hz binaural beating
		pSub1 += 2.0 * math.Pi * 62.0 / float64(sampleRate)
		pSub2 += 2.0 * math.Pi * 65.5 / float64(sampleRate)
		subDrone := 0.5 * (math.Sin(pSub1) + math.Sin(pSub2)) * (0.75 + 0.25*math.Sin(2.0*math.Pi*1.4*t))

		// Eerie theremin wail: rises slightly then bends downward into a minor-second/tritone groan
		vibrato := math.Sin(2.0*math.Pi*(4.8+2.4*prog)*t) * (14.0 + 18.0*prog)
		fLead := 520.0 + 75.0*math.Sin(math.Pi*prog) - 245.0*prog*prog + vibrato
		fTri := fLead*1.4142 + 9.0*math.Cos(2.0*math.Pi*2.7*t)
		fMod := fLead * 2.5

		pLead += 2.0 * math.Pi * fLead / float64(sampleRate)
		pTritone += 2.0 * math.Pi * fTri / float64(sampleRate)
		pMod += 2.0 * math.Pi * fMod / float64(sampleRate)

		fmIndex := 0.35 + 0.45*math.Sin(2.0*math.Pi*2.1*t)
		tremolo := 0.65 + 0.35*math.Sin(2.0*math.Pi*7.5*t)
		wail := (0.62*math.Sin(pLead+fmIndex*math.Sin(pMod)) + 0.38*math.Sin(pTritone)) * tremolo

		// Deterministic pseudo-random sparse static/Geiger crackle
		rng = rng*1664525 + 1013904223
		noise := (float64(rng>>16)/32768.0 - 1.0)
		crackle := 0.0
		if (rng & 0x3FF) < 7 {
			crackle = noise * 0.42
		} else {
			crackle = noise * 0.035
		}

		mix := (0.34*subDrone + 0.56*wail + crackle) * env * 11200.0
		if mix > 32000 {
			mix = 32000
		} else if mix < -32000 {
			mix = -32000
		}
		samples[i] = int16(mix)
	}

	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for paranormal tone")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for paranormal tone")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized horror paranormal anomaly tone (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func (d *Desktop) playParanormalTone() {
	if d.AudioReady && d.ParanormalSound.FrameCount > 0 {
		rl.PlaySound(d.ParanormalSound)
		d.log.Logf("INFO", "played paranormal anomaly alert tone")
	} else {
		d.playSiren()
	}
}

func (d *Desktop) playLowBatTone() {
	if d.AudioReady && d.LowBatSound.FrameCount > 0 {
		rl.PlaySound(d.LowBatSound)
		d.log.Logf("INFO", "played low-battery descending alert tone")
	} else {
		d.playSiren()
	}
}

func generateDeliveryChime(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Crisp ascending two-note confirmation chime: E5 (659.25Hz) -> B5 (987.77Hz) (~0.32s)
	numSamples := int(sampleRate) * 32 / 100
	samples := make([]int16, numSamples)
	half := numSamples / 2
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		freq := 659.25
		localIdx := i
		segLen := half
		if i >= half {
			freq = 987.77
			localIdx = i - half
			segLen = numSamples - half
		}
		env := 1.0 - (float64(localIdx) / float64(segLen))
		if localIdx < 160 {
			env *= float64(localIdx) / 160.0
		}
		val := (0.78*math.Sin(2.0*math.Pi*freq*t) + 0.22*math.Sin(4.0*math.Pi*freq*t)) * env * 7800.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for delivery chime")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for delivery chime")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized outbound delivery confirmation chime (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func (d *Desktop) playDeliveryChime() {
	if d.AudioReady && d.DeliverySound.FrameCount > 0 {
		rl.PlaySound(d.DeliverySound)
		d.log.Logf("INFO", "played outbound LXMF delivery confirmation chime")
	} else {
		d.playChirp()
	}
}

func (d *Desktop) playChirp() {
	if d.AudioReady && d.BeepSound.FrameCount > 0 {
		rl.PlaySound(d.BeepSound)
		d.log.Logf("TRACE", "played UI chirp")
	}
}

func (d *Desktop) playSiren() {
	if d.AudioReady && d.SirenSound.FrameCount > 0 {
		rl.PlaySound(d.SirenSound)
		d.log.Logf("INFO", "played emergency alert siren")
	}
}
