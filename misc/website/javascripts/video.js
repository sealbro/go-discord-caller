// Nothing loads from YouTube until a visitor presses play: the thumbnail is
// served by this site, and the player (youtube-nocookie.com) replaces it on click.
// Without JavaScript the link opens the video on YouTube.
(function () {
  function play(link) {
    var id = link.getAttribute("data-yt");
    var frame = document.createElement("iframe");
    frame.src = "https://www.youtube-nocookie.com/embed/" + encodeURIComponent(id) + "?autoplay=1&rel=0";
    frame.title = link.getAttribute("aria-label") || "Video";
    frame.allow = "autoplay; encrypted-media; picture-in-picture; fullscreen";
    frame.allowFullscreen = true;
    frame.referrerPolicy = "strict-origin-when-cross-origin";
    frame.className = "gdc-video__frame";
    link.replaceWith(frame);
    frame.focus();
  }

  document.addEventListener("click", function (event) {
    var link = event.target.closest("a.gdc-video[data-yt]");
    if (!link || event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
      return;
    }
    event.preventDefault();
    play(link);
  });
})();
