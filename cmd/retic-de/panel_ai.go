package main

import (
	rl "github.com/gen2brain/raylib-go/raylib"
)

// drawAIPanel draws the AI panel's contents and handles its input.
func (d *Desktop) drawAIPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}
	askW := float32(72)
	boxW := innerW - askW - 6
	if boxW < 90 {
		boxW = 90
	}
	rAskIn := rl.NewRectangle(float32(x), float32(y), boxW, 22)
	rAskBtn := rl.NewRectangle(float32(x)+boxW+6, float32(y), askW, 22)
	drawBevelBox(rAskIn, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rAskBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	rl.DrawText(fitTextToWidth("ASK AI: "+d.LLMPrompt+"_", 12, boxW-10), int32(rAskIn.X)+6, int32(rAskIn.Y)+4, 12, ColPhosphor)
	drawCenteredLabel(rAskBtn, "QUERY", int32(rAskBtn.Y)+5, 11, ColPhosphor)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAskBtn) {
		d.askLocalLLMAsync()
		d.playChirp()
	}
	if d.Focused == PanelAI {
		readLineInput(&d.LLMPrompt, 180)
		if rl.IsKeyPressed(rl.KeyEnter) {
			d.askLocalLLMAsync()
			d.playChirp()
		}
	}
	y += 28

	d.mu.Lock()
	replyLines := append([]string(nil), d.LLMReply...)
	endpoint := d.LLMEndpoint
	d.mu.Unlock()
	if len(replyLines) == 0 {
		for _, hl := range []string{
			"Ask a question and press Enter. Your latest message, the field journal",
			"and matching lines from ~/.local/share/retic-de/docs/ are sent as context.",
			"",
			"Endpoint: " + endpoint,
		} {
			if y >= maxY {
				break
			}
			rl.DrawText(fitTextToWidth(hl, 11, innerW), x, y, 11, ColDim)
			y += 15
		}
	}
	for _, rlLine := range replyLines {
		if y >= maxY {
			break
		}
		rl.DrawText(fitTextToWidth(rlLine, 12, innerW), x, y, 12, ColAmber)
		y += 16
	}

}
