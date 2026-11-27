package ml

// U-Net forward pass — точный перенос model.py UNet (w=32, 24 класса).

// Inc — только блок inc (для отладки сверки с torch).
func Inc(wt Weights, x []float32, h, w int) []float32 {
	buf := make([]float32, 32*h*w)
	r, _ := block(x, 1, h, w, "inc", wt, buf)
	return r
}

// Forward — возвращает логиты [n_classes, H, W] для одноканального входа [1,H,W].
// H, W должны быть кратны 16 (predict дополняет до кратного 32).
func Forward(wt Weights, x []float32, h, w int, nClasses int) []float32 {
	// inc
	incBuf := make([]float32, 32*h*w)
	s0, _ := block(x, 1, h, w, "inc", wt, incBuf)

	// down0
	p0 := maxpool2d(s0, 32, h, w)
	h1, w1 := h/2, w/2
	buf1 := make([]float32, 64*h1*w1)
	s1, _ := block(p0, 32, h1, w1, "downs.0", wt, buf1)

	// down1
	p1 := maxpool2d(s1, 64, h1, w1)
	h2, w2 := h1/2, w1/2
	buf2 := make([]float32, 128*h2*w2)
	s2, _ := block(p1, 64, h2, w2, "downs.1", wt, buf2)

	// down2
	p2 := maxpool2d(s2, 128, h2, w2)
	h3, w3 := h2/2, w2/2
	buf3 := make([]float32, 256*h3*w3)
	s3, _ := block(p2, 128, h3, w3, "downs.2", wt, buf3)

	// down3
	p3 := maxpool2d(s3, 256, h3, w3)
	h4, w4 := h3/2, w3/2
	buf4 := make([]float32, 512*h4*w4)
	y, _ := block(p3, 256, h4, w4, "downs.3", wt, buf4)

	// up0: convT 512->256, cat s3 (256) -> 512, block(512,256)
	y, _, _ = upStep(wt, y, 512, h4, w4, "ups.0", s3, 256, h3, w3, "upb.0")

	// up1: convT 256->128, cat s2 (128) -> 256, block(256,128)
	y, _, _ = upStep(wt, y, 256, h3, w3, "ups.1", s2, 128, h2, w2, "upb.1")

	// up2: convT 128->64, cat s1 (64) -> 128, block(128,64)
	y, _, _ = upStep(wt, y, 128, h2, w2, "ups.2", s1, 64, h1, w1, "upb.2")

	// up3: convT 64->32, cat s0 (32) -> 64, block(64,32)
	y, hOut, wOut := upStep(wt, y, 64, h1, w1, "ups.3", s0, 32, h, w, "upb.3")

	// out: conv 1x1 32 -> nClasses (с bias)
	return outConv(wt, y, 32, hOut, wOut, nClasses)
}

// upStep — convTranspose + cat + block. Возвращает [cOut, 2*hIn, 2*wIn].
func upStep(wt Weights, x []float32, cIn, hIn, wIn int, upPrefix string,
	skip []float32, skipC, skipH, skipW int, blockPrefix string) ([]float32, int, int) {
	u, _, _ := convTranspose2d(x, cIn, hIn, wIn, wt[upPrefix+".weight"], wt[upPrefix+".bias"].Data)
	cat := catChannels(u, skip)
	cCat := cIn/2 + skipC // cIn convT out = cIn/2; + skipC = cIn
	_ = cCat
	outC := wt[blockPrefix+".c.0.weight"].Shape[0]
	hOut, wOut := hIn*2, wIn*2
	buf := make([]float32, outC*hOut*wOut)
	r, _ := block(cat, cCat, hOut, wOut, blockPrefix, wt, buf)
	return r, hOut, wOut
}

// catChannels — конкатенация двух [C,H,W] вдоль каналов.
func catChannels(a, b []float32) []float32 {
	out := make([]float32, len(a)+len(b))
	copy(out, a)
	copy(out[len(a):], b)
	return out
}

// outConv — свёртка 1x1 с bias (nClasses = len(CLASSES)).
func outConv(wt Weights, x []float32, cIn, h, w int, nClasses int) []float32 {
	wg := wt["out.weight"]
	bias := wt["out.bias"]
	out := make([]float32, nClasses*h*w)
	for oc := 0; oc < nClasses; oc++ {
		b := bias.Data[oc]
		ob := oc * h * w
		for i := 0; i < h*w; i++ {
			acc := b
			for ic := 0; ic < cIn; ic++ {
				acc += x[ic*h*w+i] * wg.Data[(oc*cIn+ic)]
			}
			out[ob+i] = acc
		}
	}
	return out
}
