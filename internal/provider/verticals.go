package provider

// KnownVerticals defines validation and display order independently of which
// provider instances are currently enabled.
func KnownVerticals() []Vertical {
	return []Vertical{VerticalWeb, VerticalImages, VerticalMaps, VerticalNews, VerticalVideos}
}
